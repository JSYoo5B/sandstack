package network

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrSecurityGroupRuleNotFound  = errors.New("security group rule not found")
	ErrSecurityGroupRuleForbidden = errors.New("security group rule creation is forbidden")
	ErrSecurityGroupRuleExists    = errors.New("security group rule already exists")
)

type SecurityGroupRuleExistsError struct{ RuleID string }

func (e *SecurityGroupRuleExistsError) Error() string {
	return ErrSecurityGroupRuleExists.Error() + ": " + e.RuleID
}

func (e *SecurityGroupRuleExistsError) Unwrap() error { return ErrSecurityGroupRuleExists }

type SecurityGroupRuleDetail struct {
	Rule             domain.SecurityGroupRule
	GroupID          string
	ProjectID        string
	BelongsToDefault bool
}

type SecurityGroupRuleFilter struct {
	IDs            []string
	Descriptions   []string
	Revisions      RevisionFilter
	GroupIDs       []string
	RemoteGroupIDs []string

	RemoteAddressGroupIDs []string

	RemoteIPPrefixes  []netip.Prefix
	PortRangeMinimums []int
	PortRangeMaximums []int
	Protocols         []string
	Directions        []string
	EtherTypes        []string
	ProjectIDs        []string
	TenantIDs         []string
	AllProjects       bool
	// Admin may create the default group of a project that the filter names.
	Admin bool
}

func (f SecurityGroupRuleFilter) matches(detail SecurityGroupRuleDetail) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, detail.Rule.ID)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, detail.Rule.Description)) &&
		f.Revisions.matches(detail.Rule.StandardAttributes) &&
		(len(f.GroupIDs) == 0 || slices.Contains(f.GroupIDs, detail.GroupID)) &&
		(len(f.RemoteGroupIDs) == 0 || (detail.Rule.RemoteGroupID != "" &&
			slices.Contains(f.RemoteGroupIDs, detail.Rule.RemoteGroupID))) &&
		(len(f.RemoteAddressGroupIDs) == 0 || (detail.Rule.RemoteAddressGroupID != "" &&
			slices.Contains(f.RemoteAddressGroupIDs, detail.Rule.RemoteAddressGroupID))) &&
		(len(f.RemoteIPPrefixes) == 0 || (detail.Rule.RemoteIPPrefix.IsValid() &&
			slices.Contains(f.RemoteIPPrefixes, detail.Rule.RemoteIPPrefix))) &&
		(len(f.PortRangeMinimums) == 0 || (detail.Rule.PortRangeMin != nil &&
			slices.Contains(f.PortRangeMinimums, *detail.Rule.PortRangeMin))) &&
		(len(f.PortRangeMaximums) == 0 || (detail.Rule.PortRangeMax != nil &&
			slices.Contains(f.PortRangeMaximums, *detail.Rule.PortRangeMax))) &&
		(len(f.Protocols) == 0 || slices.Contains(f.Protocols, detail.Rule.Protocol)) &&
		(len(f.Directions) == 0 || slices.Contains(f.Directions, detail.Rule.Direction)) &&
		(len(f.EtherTypes) == 0 || slices.Contains(f.EtherTypes, detail.Rule.EtherType)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, detail.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, detail.ProjectID))
}

func (s *Service) ListSecurityGroupRules(projectID string, filter SecurityGroupRuleFilter) ([]SecurityGroupRuleDetail, error) {
	page, err := s.ListSecurityGroupRulesPage(projectID, filter, PageOptions{})
	return page.Items, err
}

func (s *Service) ListSecurityGroupRulesPage(
	projectID string, filter SecurityGroupRuleFilter, options PageOptions,
) (Page[SecurityGroupRuleDetail], error) {
	rules := []SecurityGroupRuleDetail{}
	var marker *SecurityGroupRuleDetail
	s.mu.Lock()
	if err := s.ensureListedDefaultGroup(projectID, filter.Admin, filter.ProjectIDs, filter.TenantIDs); err != nil {
		s.mu.Unlock()
		return Page[SecurityGroupRuleDetail]{}, err
	}
	if options.Limit > 0 && options.Marker != "" {
		groupID := s.securityGroupRuleGroups[options.Marker]
		group := s.securityGroups[groupID]
		for _, rule := range group.Rules {
			if rule.ID == options.Marker {
				detail := s.describeSecurityGroupRule(group, rule)
				marker = &detail
				break
			}
		}
	}
	for _, group := range s.securityGroups {
		if !filter.AllProjects && group.ProjectID != projectID {
			continue
		}
		for _, rule := range group.Rules {
			detail := s.describeSecurityGroupRule(group, rule)
			if filter.matches(detail) {
				rules = append(rules, detail)
			}
		}
	}
	s.mu.Unlock()
	return paginate(rules, options, marker, securityGroupRuleSortFields,
		func(detail SecurityGroupRuleDetail) string { return detail.Rule.ID },
	), nil
}

func (s *Service) GetSecurityGroupRule(projectID, ruleID string) (SecurityGroupRuleDetail, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	group, index := s.findOwnedSecurityGroupRule(projectID, ruleID)
	if index < 0 {
		return SecurityGroupRuleDetail{}, s.securityGroupRuleAccessError(projectID, ruleID)
	}
	return s.describeSecurityGroupRule(group, group.Rules[index]), nil
}

func (s *Service) CreateSecurityGroupRule(projectID, groupID string, rule domain.SecurityGroupRule) (SecurityGroupRuleDetail, error) {
	details, err := s.CreateSecurityGroupRules(projectID, groupID, []domain.SecurityGroupRule{rule})
	if err != nil {
		return SecurityGroupRuleDetail{}, err
	}
	return details[0], nil
}

func (s *Service) DeleteSecurityGroupRule(projectID, ruleID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, index := s.findOwnedSecurityGroupRule(projectID, ruleID)
	if index < 0 {
		return s.securityGroupRuleAccessError(projectID, ruleID)
	}
	if err := checkRevision(ifMatch, group.Rules[index].StandardAttributes); err != nil {
		return err
	}
	group.Rules = slices.Delete(group.Rules, index, index+1)
	s.revise(&group.StandardAttributes)
	s.securityGroups[group.ID] = group
	delete(s.securityGroupRuleGroups, ruleID)
	return nil
}

// Shared parent visibility permits nested rule reads, not standalone rule APIs.
func (s *Service) securityGroupRuleAccessError(projectID, ruleID string) error {
	group := s.securityGroups[s.securityGroupRuleGroups[ruleID]]
	if group.ProjectID != projectID && s.visibleSecurityGroup(group, projectID) {
		return ErrSecurityGroupRuleForbidden
	}
	return ErrSecurityGroupRuleNotFound
}

func (s *Service) findOwnedSecurityGroupRule(projectID, ruleID string) (domain.SecurityGroup, int) {
	groupID := s.securityGroupRuleGroups[ruleID]
	group, found := s.securityGroups[groupID]
	if !found || group.ProjectID != projectID {
		return domain.SecurityGroup{}, -1
	}
	return group, slices.IndexFunc(group.Rules, func(rule domain.SecurityGroupRule) bool {
		return rule.ID == ruleID
	})
}

type securityGroupRuleKey struct {
	direction      string
	etherType      string
	protocol       string
	portRangeMin   int
	portRangeMax   int
	remoteGroupID  string
	remoteIPPrefix netip.Prefix

	remoteAddressGroupID string
}

var (
	anyIPv4Prefix = netip.MustParsePrefix("0.0.0.0/0")
	anyIPv6Prefix = netip.MustParsePrefix("::/0")
)

func securityGroupRuleSignature(rule domain.SecurityGroupRule) securityGroupRuleKey {
	key := securityGroupRuleKey{
		direction: rule.Direction, etherType: rule.EtherType, protocol: rule.Protocol,
		portRangeMin: -1, portRangeMax: -1, remoteGroupID: rule.RemoteGroupID, remoteIPPrefix: rule.RemoteIPPrefix,
		remoteAddressGroupID: rule.RemoteAddressGroupID,
	}
	if number, found := domain.IPProtocolNumbers[rule.Protocol]; found {
		key.protocol = strconv.Itoa(number)
	}
	if rule.PortRangeMin != nil {
		key.portRangeMin = *rule.PortRangeMin
	}
	if rule.PortRangeMax != nil {
		key.portRangeMax = *rule.PortRangeMax
	}
	if key.remoteIPPrefix == anyIPv4Prefix || key.remoteIPPrefix == anyIPv6Prefix {
		key.remoteIPPrefix = netip.Prefix{}
	}
	return key
}

func (s *Service) describeSecurityGroupRule(group domain.SecurityGroup, rule domain.SecurityGroupRule) SecurityGroupRuleDetail {
	return SecurityGroupRuleDetail{
		Rule: cloneSecurityGroupRule(rule), GroupID: group.ID, ProjectID: cmp.Or(rule.ProjectID, group.ProjectID),
		BelongsToDefault: s.defaultSecurityGroups[group.ProjectID] == group.ID,
	}
}

func cloneSecurityGroupRule(rule domain.SecurityGroupRule) domain.SecurityGroupRule {
	if rule.PortRangeMin != nil {
		value := *rule.PortRangeMin
		rule.PortRangeMin = &value
	}
	if rule.PortRangeMax != nil {
		value := *rule.PortRangeMax
		rule.PortRangeMax = &value
	}
	return rule
}
