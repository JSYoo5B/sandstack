package network

import (
	"errors"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrQoSPolicyNotFound = errors.New("QoS policy not found")
	ErrQoSRuleNotFound   = errors.New("QoS rule not found")
)

// QoSRuleConflictError names the rule that already occupies a policy's
// bandwidth limit for a direction.
type QoSRuleConflictError struct {
	RuleID string
}

func (e *QoSRuleConflictError) Error() string {
	return "the QoS policy already has a rule of this type"
}

// QoSAttachment asks to bind a network or port to a QoS policy, or to unbind it
// when PolicyID is empty. ProjectID and AllProjects describe who asks.
type QoSAttachment struct {
	PolicyID    string
	ProjectID   string
	AllProjects bool
}

func (a *QoSAttachment) apply(current string) string {
	if a == nil {
		return current
	}
	return a.PolicyID
}

// QoSAttachmentError reports a policy that the caller cannot bind, or with
// Removal set, a bound policy that the caller cannot replace.
type QoSAttachmentError struct {
	PolicyID string
	Removal  bool
}

func (e *QoSAttachmentError) Error() string { return "the QoS policy is not accessible" }

// QoSPolicyInUseError names one resource bound to a policy.
type QoSPolicyInUseError struct {
	ObjectType string
	ObjectID   string
}

func (e *QoSPolicyInUseError) Error() string { return "the QoS policy is in use" }

var ErrQoSPolicyUnshare = errors.New("the shared QoS policy is in use")

type QoSPolicyCreate struct {
	Name        string
	Description string
	Shared      bool
}

type QoSPolicyUpdate struct {
	Name        *string
	Description *string
	Shared      *bool
}

type QoSBandwidthLimitRuleUpdate struct {
	MaxKBps      *int
	MaxBurstKBps *int
}

type QoSPolicyListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	ProjectIDs   []string
	TenantIDs    []string
	Shared       []bool
	AllProjects  bool
}

func (f QoSPolicyListFilter) matches(item domain.QoSPolicy) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, item.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, item.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, item.Description)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, item.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, item.ProjectID)) &&
		(len(f.Shared) == 0 || slices.Contains(f.Shared, item.Shared))
}

type QoSBandwidthLimitRuleListFilter struct {
	IDs       []string
	MaxKBps   []int
	MaxBursts []int
}

func (f QoSBandwidthLimitRuleListFilter) matches(rule domain.QoSBandwidthLimitRule) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, rule.ID)) &&
		(len(f.MaxKBps) == 0 || slices.Contains(f.MaxKBps, rule.MaxKBps)) &&
		(len(f.MaxBursts) == 0 || slices.Contains(f.MaxBursts, rule.MaxBurstKBps))
}

func cloneQoSPolicy(item domain.QoSPolicy) domain.QoSPolicy {
	item.Rules = slices.Clone(item.Rules)
	return item
}

func (s *Service) visibleQoSPolicy(projectID, id string) (domain.QoSPolicy, error) {
	item, ok := s.qosPolicies[id]
	if !ok || (item.ProjectID != projectID && !item.Shared) {
		return domain.QoSPolicy{}, ErrQoSPolicyNotFound
	}
	return cloneQoSPolicy(item), nil
}

func (s *Service) ownedQoSPolicy(projectID, id string) (domain.QoSPolicy, error) {
	item, err := s.visibleQoSPolicy(projectID, id)
	if err == nil && item.ProjectID != projectID {
		return domain.QoSPolicy{}, ErrQoSPolicyNotFound
	}
	return item, err
}

func (s *Service) checkQoSAttachment(current string, attachment *QoSAttachment) error {
	if attachment == nil {
		return nil
	}
	accessible := func(id string) bool {
		item, ok := s.qosPolicies[id]
		return ok && (attachment.AllProjects || item.ProjectID == attachment.ProjectID || item.Shared)
	}
	if current != "" && !accessible(current) {
		return &QoSAttachmentError{PolicyID: current, Removal: true}
	}
	if attachment.PolicyID != "" && !accessible(attachment.PolicyID) {
		return &QoSAttachmentError{PolicyID: attachment.PolicyID}
	}
	return nil
}

func (s *Service) qosPolicyUse(policyID string) *QoSPolicyInUseError {
	use := &QoSPolicyInUseError{ObjectType: "port"}
	for id, port := range s.ports {
		if port.QoSPolicyID == policyID && (use.ObjectID == "" || id < use.ObjectID) {
			use.ObjectID = id
		}
	}
	if use.ObjectID != "" {
		return use
	}
	use.ObjectType = "network"
	for id, network := range s.networks {
		if network.QoSPolicyID == policyID && (use.ObjectID == "" || id < use.ObjectID) {
			use.ObjectID = id
		}
	}
	if use.ObjectID != "" {
		return use
	}
	return nil
}

func ruleIndex(item domain.QoSPolicy, ruleID string) (int, error) {
	index := slices.IndexFunc(item.Rules, func(rule domain.QoSBandwidthLimitRule) bool {
		return rule.ID == ruleID
	})
	if index < 0 {
		return 0, ErrQoSRuleNotFound
	}
	return index, nil
}

func (s *Service) CreateQoSPolicy(projectID string, request QoSPolicyCreate) (domain.QoSPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := s.allocateID(nil)
	if err != nil {
		return domain.QoSPolicy{}, err
	}
	item := domain.QoSPolicy{
		ID: id, ProjectID: projectID, Name: request.Name, Description: request.Description,
		Shared: request.Shared, StandardAttributes: s.newStandardAttributes(0),
	}
	s.qosPolicies[id] = item
	return cloneQoSPolicy(item), nil
}

func (s *Service) GetQoSPolicy(projectID, id string) (domain.QoSPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.visibleQoSPolicy(projectID, id)
}

func (s *Service) QoSPolicyTarget(id string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, found := s.qosPolicies[id]
	if !found {
		return nil, false
	}
	target := ownerTarget(item.ID, item.ProjectID)
	target["shared"] = item.Shared
	return target, true
}

func (s *Service) ListQoSPoliciesPage(
	projectID string, filter QoSPolicyListFilter, options PageOptions,
) Page[domain.QoSPolicy] {
	s.mu.RLock()
	visible := func(item domain.QoSPolicy) bool {
		return filter.AllProjects || item.ProjectID == projectID || item.Shared
	}
	var marker *domain.QoSPolicy
	if item, ok := s.qosPolicies[options.Marker]; ok && options.Limit > 0 && visible(item) {
		marker = &item
	}
	items := []domain.QoSPolicy{}
	for _, item := range s.qosPolicies {
		if visible(item) && filter.matches(item) {
			items = append(items, cloneQoSPolicy(item))
		}
	}
	s.mu.RUnlock()

	return paginate(items, options, marker, qosPolicySortFields,
		func(item domain.QoSPolicy) string { return item.ID })
}

func (s *Service) UpdateQoSPolicy(projectID, id string, changes QoSPolicyUpdate) (domain.QoSPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, id)
	if err != nil {
		return domain.QoSPolicy{}, err
	}
	before := cloneQoSPolicy(item)
	if changes.Name != nil {
		item.Name = *changes.Name
	}
	if changes.Description != nil {
		item.Description = *changes.Description
	}
	if changes.Shared != nil {
		if item.Shared && !*changes.Shared && s.qosPolicyUse(id) != nil {
			return domain.QoSPolicy{}, ErrQoSPolicyUnshare
		}
		item.Shared = *changes.Shared
	}
	s.reviseIfChanged(before, item, &item.StandardAttributes)
	s.qosPolicies[id] = item
	return cloneQoSPolicy(item), nil
}

func (s *Service) DeleteQoSPolicy(projectID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.ownedQoSPolicy(projectID, id); err != nil {
		return err
	}
	if use := s.qosPolicyUse(id); use != nil {
		return use
	}
	delete(s.qosPolicies, id)
	return nil
}

func (s *Service) CreateQoSBandwidthLimitRule(
	projectID, policyID string, rule domain.QoSBandwidthLimitRule,
) (domain.QoSBandwidthLimitRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	if len(item.Rules) > 0 {
		return domain.QoSBandwidthLimitRule{}, &QoSRuleConflictError{RuleID: item.Rules[0].ID}
	}
	if rule.ID, err = s.allocateID(nil); err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	item.Rules = append(item.Rules, rule)
	s.revise(&item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return rule, nil
}

func (s *Service) GetQoSBandwidthLimitRule(
	projectID, policyID, ruleID string,
) (domain.QoSBandwidthLimitRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, err := s.visibleQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	index, err := ruleIndex(item, ruleID)
	if err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	return item.Rules[index], nil
}

func (s *Service) ListQoSBandwidthLimitRulesPage(
	projectID, policyID string, filter QoSBandwidthLimitRuleListFilter, options PageOptions,
) (Page[domain.QoSBandwidthLimitRule], error) {
	s.mu.RLock()
	item, err := s.visibleQoSPolicy(projectID, policyID)
	s.mu.RUnlock()
	if err != nil {
		return Page[domain.QoSBandwidthLimitRule]{}, err
	}
	var marker *domain.QoSBandwidthLimitRule
	if index, err := ruleIndex(item, options.Marker); err == nil && options.Limit > 0 {
		found := item.Rules[index]
		marker = &found
	}
	rules := slices.DeleteFunc(item.Rules, func(rule domain.QoSBandwidthLimitRule) bool {
		return !filter.matches(rule)
	})
	return paginate(rules, options, marker, qosRuleSortFields,
		func(rule domain.QoSBandwidthLimitRule) string { return rule.ID }), nil
}

func (s *Service) UpdateQoSBandwidthLimitRule(
	projectID, policyID, ruleID string, changes QoSBandwidthLimitRuleUpdate,
) (domain.QoSBandwidthLimitRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	index, err := ruleIndex(item, ruleID)
	if err != nil {
		return domain.QoSBandwidthLimitRule{}, err
	}
	before := item.Rules[index]
	if changes.MaxKBps != nil {
		item.Rules[index].MaxKBps = *changes.MaxKBps
	}
	if changes.MaxBurstKBps != nil {
		item.Rules[index].MaxBurstKBps = *changes.MaxBurstKBps
	}
	s.reviseIfChanged(before, item.Rules[index], &item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return item.Rules[index], nil
}

func (s *Service) DeleteQoSBandwidthLimitRule(projectID, policyID, ruleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return err
	}
	index, err := ruleIndex(item, ruleID)
	if err != nil {
		return err
	}
	item.Rules = slices.Delete(item.Rules, index, index+1)
	s.revise(&item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return nil
}
