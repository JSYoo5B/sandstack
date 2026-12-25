package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrDefaultSecurityGroupRuleNotFound = errors.New("default security group rule not found")
	ErrDefaultSecurityGroupRuleExists   = errors.New("default security group rule already exists")
	errDefaultRuleReference             = errors.New("default security group rule references a missing resource")
)

type DefaultSecurityGroupRuleExistsError struct{ RuleID string }

func (e *DefaultSecurityGroupRuleExistsError) Error() string {
	return ErrDefaultSecurityGroupRuleExists.Error() + ": " + e.RuleID
}

func (e *DefaultSecurityGroupRuleExistsError) Unwrap() error {
	return ErrDefaultSecurityGroupRuleExists
}

const (
	legacyEgressRuleDescription  = "Legacy default SG rule for egress traffic"
	legacyIngressRuleDescription = "Legacy default SG rule for ingress traffic"
)

var seededDefaultRuleIDs = [4]string{
	"6d0d9b3b-9f0e-4f57-9b55-1c55a8a0a3b1", "b8a1f0c2-2d5e-4a43-8a2a-6f4c6f0b7c12",
	"0e5b7a9d-5c1f-4a7e-9a3d-2b8c4e1f6d23", "f4c2a6e8-7b39-4d51-ae0c-9d1f3a5b8e34",
}

func seededDefaultRules() []domain.SecurityGroupDefaultRule {
	rule := func(index int, direction, etherType, remote, description string) domain.SecurityGroupDefaultRule {
		return domain.SecurityGroupDefaultRule{
			Rule: domain.SecurityGroupRule{
				ID: seededDefaultRuleIDs[index], Direction: direction, EtherType: etherType,
				RemoteGroupID: remote, Description: description,
			},
			UsedInDefault:    true,
			UsedInNonDefault: remote == "",
		}
	}
	return []domain.SecurityGroupDefaultRule{
		rule(0, "egress", "IPv4", "", legacyEgressRuleDescription),
		rule(1, "egress", "IPv6", "", legacyEgressRuleDescription),
		rule(2, "ingress", "IPv4", domain.ParentSecurityGroup, legacyIngressRuleDescription),
		rule(3, "ingress", "IPv6", domain.ParentSecurityGroup, legacyIngressRuleDescription),
	}
}

func (s *Service) templateRules(defaultGroup bool) []domain.SecurityGroupDefaultRule {
	var selected []domain.SecurityGroupDefaultRule
	for _, template := range s.defaultRules {
		if (defaultGroup && template.UsedInDefault) || (!defaultGroup && template.UsedInNonDefault) {
			selected = append(selected, template)
		}
	}
	return selected
}

// ids holds the group ID followed by one ID for each template.
func (s *Service) rulesFromTemplates(
	templates []domain.SecurityGroupDefaultRule, ids []string,
) ([]domain.SecurityGroupRule, error) {
	rules := make([]domain.SecurityGroupRule, len(templates))
	for i, template := range templates {
		rule := cloneSecurityGroupRule(template.Rule)
		rule.ID, rule.Description, rule.NullDescription = ids[i+1], "", true
		if rule.RemoteGroupID == domain.ParentSecurityGroup {
			rule.RemoteGroupID = ids[0]
		} else if _, found := s.securityGroups[rule.RemoteGroupID]; rule.RemoteGroupID != "" && !found {
			return nil, errDefaultRuleReference
		}
		if _, found := s.addressGroups[rule.RemoteAddressGroupID]; rule.RemoteAddressGroupID != "" && !found {
			return nil, errDefaultRuleReference
		}
		rules[i] = rule
	}
	return rules, nil
}

func (s *Service) allocateGroupIDs(count int) ([]string, error) {
	ids := make([]string, 0, count)
	for range count {
		id, err := s.allocateID(func(id string) bool { return !slices.Contains(ids, id) })
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// Duplicates are looked up only among templates used in non-default groups.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L557-L590
func (s *Service) CreateDefaultSecurityGroupRule(
	template domain.SecurityGroupDefaultRule,
) (domain.SecurityGroupDefaultRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	signature := securityGroupRuleSignature(template.Rule)
	for _, existing := range s.templateRules(false) {
		if securityGroupRuleSignature(existing.Rule) == signature {
			return domain.SecurityGroupDefaultRule{}, &DefaultSecurityGroupRuleExistsError{RuleID: existing.Rule.ID}
		}
	}
	id, err := s.allocateID(func(id string) bool { return !slices.Contains(seededDefaultRuleIDs[:], id) })
	if err != nil {
		return domain.SecurityGroupDefaultRule{}, err
	}
	template.Rule = cloneSecurityGroupRule(template.Rule)
	template.Rule.ID = id
	s.defaultRules = append(s.defaultRules, template)
	return template, nil
}

func (s *Service) GetDefaultSecurityGroupRule(id string) (domain.SecurityGroupDefaultRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, template := range s.defaultRules {
		if template.Rule.ID == id {
			template.Rule = cloneSecurityGroupRule(template.Rule)
			return template, nil
		}
	}
	return domain.SecurityGroupDefaultRule{}, ErrDefaultSecurityGroupRuleNotFound
}

func (s *Service) DeleteDefaultSecurityGroupRule(id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.defaultRules, func(t domain.SecurityGroupDefaultRule) bool { return t.Rule.ID == id })
	if index < 0 {
		return ErrDefaultSecurityGroupRuleNotFound
	}
	if err := checkRevision(ifMatch, s.defaultRules[index].Rule.StandardAttributes); err != nil {
		return err
	}
	s.defaultRules = slices.Delete(s.defaultRules, index, index+1)
	return nil
}

type DefaultSecurityGroupRuleFilter struct {
	SecurityGroupRuleFilter
	UsedInDefault    []bool
	UsedInNonDefault []bool
}

func (s *Service) ListDefaultSecurityGroupRules(
	filter DefaultSecurityGroupRuleFilter, options PageOptions,
) Page[domain.SecurityGroupDefaultRule] {
	templates := []domain.SecurityGroupDefaultRule{}
	var marker *domain.SecurityGroupDefaultRule
	s.mu.RLock()
	for _, template := range s.defaultRules {
		template.Rule = cloneSecurityGroupRule(template.Rule)
		if options.Limit > 0 && template.Rule.ID == options.Marker {
			found := template
			marker = &found
		}
		if filter.matches(SecurityGroupRuleDetail{Rule: template.Rule}) &&
			(len(filter.UsedInDefault) == 0 || slices.Contains(filter.UsedInDefault, template.UsedInDefault)) &&
			(len(filter.UsedInNonDefault) == 0 || slices.Contains(filter.UsedInNonDefault, template.UsedInNonDefault)) {
			templates = append(templates, template)
		}
	}
	s.mu.RUnlock()
	return paginate(templates, options, marker, defaultSecurityGroupRuleSortFields,
		func(template domain.SecurityGroupDefaultRule) string { return template.Rule.ID },
	)
}
