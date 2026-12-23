package network

import (
	"cmp"
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrDuplicateSecurityGroupRuleInPost = errors.New("duplicate security group rule in POST")
	ErrEmptySecurityGroupRules          = errors.New("security group rules are required")
)

// CreateSecurityGroupRules validates and reserves every rule before publishing
// the batch. All rules belong to the caller's single selected security group.
func (s *Service) CreateSecurityGroupRules(
	projectID, groupID string, rules []domain.SecurityGroupRule,
) ([]SecurityGroupRuleDetail, error) {
	return s.CreateSecurityGroupRulesAs(Caller{ProjectID: projectID}, projectID, groupID, rules)
}

// CreateSecurityGroupRulesAs resolves remote address groups as Neutron does for
// the caller: an administrator may reference another project's group.
func (s *Service) CreateSecurityGroupRulesAs(
	caller Caller, projectID, groupID string, rules []domain.SecurityGroupRule,
) ([]SecurityGroupRuleDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(rules) == 0 {
		return nil, ErrEmptySecurityGroupRules
	}
	owner := cmp.Or(rules[0].ProjectID, projectID)
	if err := s.checkSecurityGroupRuleQuotaLocked(owner, len(rules)); err != nil {
		return nil, err
	}
	for _, rule := range rules {
		if rule.RemoteGroupID != "" {
			remote, found := s.securityGroups[rule.RemoteGroupID]
			if !found || !caller.Admin && !s.visibleSecurityGroup(remote, projectID) {
				return nil, &SecurityGroupNotFoundError{ID: rule.RemoteGroupID}
			}
		}
		if rule.RemoteAddressGroupID != "" {
			addresses, found := s.addressGroups[rule.RemoteAddressGroupID]
			if !found || !(caller.Admin || s.visibleAddressGroup(addresses, projectID)) {
				return nil, &AddressGroupLookupError{ID: rule.RemoteAddressGroupID}
			}
		}
	}
	group, found := s.securityGroups[groupID]
	if !found {
		return nil, ErrSecurityGroupNotFound
	}
	if group.ProjectID != projectID {
		return nil, ErrSecurityGroupRuleForbidden
	}

	signatures := make(map[securityGroupRuleKey]struct{}, len(rules))
	for _, rule := range rules {
		signature := securityGroupRuleSignature(rule)
		if _, exists := signatures[signature]; exists {
			return nil, ErrDuplicateSecurityGroupRuleInPost
		}
		signatures[signature] = struct{}{}
	}
	for _, existing := range group.Rules {
		if _, exists := signatures[securityGroupRuleSignature(existing)]; exists {
			return nil, &SecurityGroupRuleExistsError{RuleID: existing.ID}
		}
	}

	prepared := make([]domain.SecurityGroupRule, len(rules))
	reserved := make(map[string]struct{}, len(rules))
	for i, rule := range rules {
		id, err := s.allocateID(func(id string) bool {
			_, exists := reserved[id]
			return !exists
		})
		if err != nil {
			return nil, err
		}
		reserved[id] = struct{}{}
		prepared[i] = cloneSecurityGroupRule(rule)
		prepared[i].ID = id
		prepared[i].StandardAttributes = s.newStandardAttributes(0)
	}

	group = cloneSecurityGroup(group)
	group.Rules = append(group.Rules, prepared...)
	s.revise(&group.StandardAttributes)
	s.securityGroups[group.ID] = group
	details := make([]SecurityGroupRuleDetail, len(prepared))
	for i, rule := range prepared {
		s.securityGroupRuleGroups[rule.ID] = group.ID
		details[i] = s.describeSecurityGroupRule(group, rule)
	}
	return details, nil
}
