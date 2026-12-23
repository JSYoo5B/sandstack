package network

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrQoSPolicyNotFound = errors.New("QoS policy not found")
	ErrQoSRuleNotFound   = errors.New("QoS rule not found")
)

// QoSRuleConflictError names the rule that already occupies a policy's slot for
// a type and direction.
type QoSRuleConflictError struct {
	RuleType string
	RuleID   string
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

// QoSDefaultExistsError reports a project that already has a default policy.
type QoSDefaultExistsError struct {
	ProjectID string
}

func (e *QoSDefaultExistsError) Error() string { return "the project has a default QoS policy" }

// QoSPolicyInUseError names one resource bound to a policy.
type QoSPolicyInUseError struct {
	ObjectType string
	ObjectID   string
}

func (e *QoSPolicyInUseError) Error() string { return "the QoS policy is in use" }

type QoSPolicyCreate struct {
	Name        string
	Description string
	Shared      bool
	IsDefault   bool
}

type QoSPolicyUpdate struct {
	Name        *string
	Description *string
	Shared      *bool
	IsDefault   *bool
}

type QoSRuleUpdate struct {
	MaxKBps      *int
	MaxBurstKBps *int
	MinKBps      *int
	MaxKPPS      *int
	MaxBurstKPPS *int
	MinKPPS      *int
	DSCPMark     *int
	Direction    *string
}

func (u QoSRuleUpdate) Apply(rule *domain.QoSRule) {
	if u.MaxKBps != nil {
		rule.MaxKBps = *u.MaxKBps
	}
	if u.MaxBurstKBps != nil {
		rule.MaxBurstKBps = *u.MaxBurstKBps
	}
	if u.MinKBps != nil {
		rule.MinKBps = *u.MinKBps
	}
	if u.MaxKPPS != nil {
		rule.MaxKPPS = *u.MaxKPPS
	}
	if u.MaxBurstKPPS != nil {
		rule.MaxBurstKPPS = *u.MaxBurstKPPS
	}
	if u.MinKPPS != nil {
		rule.MinKPPS = *u.MinKPPS
	}
	if u.DSCPMark != nil {
		rule.DSCPMark = *u.DSCPMark
	}
	if u.Direction != nil {
		rule.Direction = *u.Direction
	}
}

// QoSRateConflictError reports a minimum bandwidth above the bandwidth limit of
// the same direction, or a mix of directed and any-direction packet rates.
type QoSRateConflictError struct {
	Value         any
	ExistingType  string
	ExistingValue any
}

func (e *QoSRateConflictError) Error() string { return "the QoS rule rates conflict" }

var ErrQoSPlacementUpdate = errors.New("cannot update QoS rules tracked in placement")

type QoSPolicyListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	Revisions    RevisionFilter
	ProjectIDs   []string
	TenantIDs    []string
	Shared       []bool
	Tags         TagFilter
	AllProjects  bool
}

func (f QoSPolicyListFilter) matches(item domain.QoSPolicy, shared bool) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, item.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, item.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, item.Description)) &&
		f.Revisions.matches(item.StandardAttributes) && f.Tags.matches(item.Tags) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, item.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, item.ProjectID)) &&
		(len(f.Shared) == 0 || slices.Contains(f.Shared, shared))
}

type QoSRuleListFilter struct {
	IDs        []string
	MaxKBps    []int
	MaxBursts  []int
	MinKBps    []int
	MaxKPPS    []int
	PPSBursts  []int
	MinKPPS    []int
	DSCPMarks  []int
	Directions []string
}

func (f QoSRuleListFilter) matches(rule domain.QoSRule) bool {
	return matchesAny(f.IDs, rule.ID) && matchesAny(f.Directions, rule.Direction) &&
		(len(f.MaxKBps) == 0 || slices.Contains(f.MaxKBps, rule.MaxKBps)) &&
		(len(f.MaxBursts) == 0 || slices.Contains(f.MaxBursts, rule.MaxBurstKBps)) &&
		(len(f.MinKBps) == 0 || slices.Contains(f.MinKBps, rule.MinKBps)) &&
		(len(f.MaxKPPS) == 0 || slices.Contains(f.MaxKPPS, rule.MaxKPPS)) &&
		(len(f.PPSBursts) == 0 || slices.Contains(f.PPSBursts, rule.MaxBurstKPPS)) &&
		(len(f.MinKPPS) == 0 || slices.Contains(f.MinKPPS, rule.MinKPPS)) &&
		(len(f.DSCPMarks) == 0 || slices.Contains(f.DSCPMarks, rule.DSCPMark))
}

func cloneQoSPolicy(item domain.QoSPolicy) domain.QoSPolicy {
	item.Rules = slices.Clone(item.Rules)
	item.Tags = slices.Clone(item.Tags)
	return item
}

func (s *Service) visibleQoSPolicy(projectID, id string) (domain.QoSPolicy, error) {
	item, ok := s.qosPolicies[id]
	if !ok || (item.ProjectID != projectID && !s.qosPolicySharedWith(id, projectID)) {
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

func (s *Service) defaultQoSPolicyID(projectID string) string {
	for id, item := range s.qosPolicies {
		if item.IsDefault && item.ProjectID == projectID {
			return id
		}
	}
	return ""
}

func (s *Service) NetworkQoSPolicyID(networkID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.networks[networkID].QoSPolicyID
}

func (s *Service) checkQoSDefault(projectID, policyID string) error {
	if current := s.defaultQoSPolicyID(projectID); current != "" && current != policyID {
		return &QoSDefaultExistsError{ProjectID: projectID}
	}
	return nil
}

func (s *Service) checkQoSAttachment(current string, attachment *QoSAttachment) error {
	if attachment == nil {
		return nil
	}
	accessible := func(id string) bool {
		item, ok := s.qosPolicies[id]
		return ok && (attachment.AllProjects || item.ProjectID == attachment.ProjectID ||
			s.qosPolicySharedWith(id, attachment.ProjectID))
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
	use.ObjectType = "fip"
	for id, floatingIP := range s.floatingIPs {
		if floatingIP.QoSPolicyID == policyID && (use.ObjectID == "" || id < use.ObjectID) {
			use.ObjectID = id
		}
	}
	if use.ObjectID != "" {
		return use
	}
	use.ObjectType = "router"
	for id, router := range s.routers {
		if router.GatewayQoSPolicyID == policyID && (use.ObjectID == "" || id < use.ObjectID) {
			use.ObjectID = id
		}
	}
	if use.ObjectID != "" {
		return use
	}
	return nil
}

func ruleIndex(item domain.QoSPolicy, ruleType, ruleID string) (int, error) {
	index := slices.IndexFunc(item.Rules, func(rule domain.QoSRule) bool {
		return rule.ID == ruleID && rule.Type == ruleType
	})
	if index < 0 {
		return 0, ErrQoSRuleNotFound
	}
	return index, nil
}

// checkRateConflict compares a requested rate with the opposite bound that the
// policy already has. An empty direction matches every rule.
func checkRateConflict(item domain.QoSPolicy, request QoSRuleUpdate) error {
	for _, rule := range item.Rules {
		if rule.Type == domain.QoSRuleDSCPMarking ||
			(request.Direction != nil && rule.Direction != *request.Direction) {
			continue
		}
		switch {
		case rule.Type == domain.QoSRuleMinimumBandwidth && request.MaxKBps != nil && rule.MinKBps > *request.MaxKBps:
			return &QoSRateConflictError{Value: *request.MaxKBps, ExistingType: rule.Type, ExistingValue: rule.MinKBps}
		case rule.Type == domain.QoSRuleBandwidthLimit && request.MinKBps != nil && rule.MaxKBps < *request.MinKBps:
			return &QoSRateConflictError{Value: *request.MinKBps, ExistingType: rule.Type, ExistingValue: rule.MaxKBps}
		}
	}
	return nil
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/qos_policy_validator.py
func checkPacketRateDirections(item domain.QoSPolicy, candidate domain.QoSRule) error {
	if candidate.Type != domain.QoSRuleMinimumPacketRate {
		return nil
	}
	for _, rule := range item.Rules {
		if rule.ID != candidate.ID && rule.Type == candidate.Type &&
			(rule.Direction == domain.QoSDirectionAny) != (candidate.Direction == domain.QoSDirectionAny) {
			return &QoSRateConflictError{Value: candidate.Direction, ExistingType: rule.Type, ExistingValue: rule.Direction}
		}
	}
	return nil
}

func checkDuplicateRule(item domain.QoSPolicy, candidate domain.QoSRule) error {
	for _, rule := range item.Rules {
		if rule.ID != candidate.ID && rule.Type == candidate.Type && rule.Direction == candidate.Direction {
			return &QoSRuleConflictError{RuleType: candidate.Type, RuleID: rule.ID}
		}
	}
	return nil
}

func compareQoSRuleTypes(a, b domain.QoSRule) int { return strings.Compare(a.Type, b.Type) }

// checkPlacementUsage refuses minimum rate changes while a server port uses the
// policy, because Placement would track the rate.
func (s *Service) checkPlacementUsage(policyID, ruleType string) error {
	if ruleType != domain.QoSRuleMinimumBandwidth && ruleType != domain.QoSRuleMinimumPacketRate {
		return nil
	}
	for _, port := range s.ports {
		effective := cmp.Or(port.QoSPolicyID, s.networks[port.NetworkID].QoSPolicyID)
		if effective == policyID && strings.HasPrefix(port.DeviceOwner, "compute:") {
			return ErrQoSPlacementUpdate
		}
	}
	return nil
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
		StandardAttributes: s.newStandardAttributes(0),
	}
	if request.IsDefault {
		if err := s.checkQoSDefault(projectID, id); err != nil {
			return domain.QoSPolicy{}, err
		}
		item.IsDefault = true
	}
	if err := s.setQoSPolicyShared(projectID, id, request.Shared); err != nil {
		return domain.QoSPolicy{}, err
	}
	created := cloneQoSPolicy(item)
	// Upstream stores the default mark after it builds the create response, so
	// only later reads show the revision that the mark raises.
	if request.IsDefault {
		s.revise(&item.StandardAttributes)
	}
	s.qosPolicies[id] = item
	return created, nil
}

func (s *Service) GetQoSPolicy(projectID, id string) (domain.QoSPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.visibleQoSPolicy(projectID, id)
}

func (s *Service) QoSPolicyTarget(viewerProjectID, id string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, found := s.qosPolicies[id]
	if !found {
		return nil, false
	}
	target := ownerTarget(item.ID, item.ProjectID)
	target["shared"] = s.qosPolicySharedWith(id, viewerProjectID)
	return target, true
}

func (s *Service) ListQoSPoliciesPage(
	projectID string, filter QoSPolicyListFilter, options PageOptions,
) Page[domain.QoSPolicy] {
	s.mu.RLock()
	visible := func(item domain.QoSPolicy) bool {
		return filter.AllProjects || item.ProjectID == projectID || s.qosPolicySharedWith(item.ID, projectID)
	}
	var marker *domain.QoSPolicy
	if item, ok := s.qosPolicies[options.Marker]; ok && options.Limit > 0 && visible(item) {
		marker = &item
	}
	items := []domain.QoSPolicy{}
	for _, item := range s.qosPolicies {
		if visible(item) && filter.matches(item, s.qosPolicySharedWith(item.ID, projectID)) {
			items = append(items, cloneQoSPolicy(item))
		}
	}
	s.mu.RUnlock()

	return paginate(items, options, marker, qosPolicySortFields,
		func(item domain.QoSPolicy) string { return item.ID })
}

func (s *Service) UpdateQoSPolicy(projectID, id string, changes QoSPolicyUpdate, ifMatch ...*RevisionMatch) (domain.QoSPolicy, error) {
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
	if changes.IsDefault != nil {
		if *changes.IsDefault {
			if err := s.checkQoSDefault(item.ProjectID, id); err != nil {
				return domain.QoSPolicy{}, err
			}
		}
		item.IsDefault = *changes.IsDefault
	}
	if err := checkRevision(ifMatch, item.StandardAttributes); err != nil {
		return domain.QoSPolicy{}, err
	}
	if changes.Shared != nil {
		if err := s.setQoSPolicyShared(item.ProjectID, id, *changes.Shared); err != nil {
			return domain.QoSPolicy{}, err
		}
	}
	s.reviseIfChanged(before, item, &item.StandardAttributes)
	s.qosPolicies[id] = item
	return cloneQoSPolicy(item), nil
}

func (s *Service) DeleteQoSPolicy(projectID, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, id)
	if err != nil {
		return err
	}
	if use := s.qosPolicyUse(id); use != nil {
		return use
	}
	if err := checkRevision(ifMatch, item.StandardAttributes); err != nil {
		return err
	}
	delete(s.qosPolicies, id)
	s.deleteRBACPoliciesForObject(domain.RBACObjectQoSPolicy, id)
	return nil
}

// CreateQoSRule adds a rule of the given type. The request carries the values
// that the create body and its attribute defaults set.
func (s *Service) CreateQoSRule(
	projectID, policyID, ruleType string, request QoSRuleUpdate,
) (domain.QoSRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSRule{}, err
	}
	if err := checkRateConflict(item, request); err != nil {
		return domain.QoSRule{}, err
	}
	rule := domain.QoSRule{Type: ruleType}
	if ruleType != domain.QoSRuleDSCPMarking {
		rule.Direction = domain.QoSDirectionEgress
	}
	request.Apply(&rule)
	if err := checkPacketRateDirections(item, rule); err != nil {
		return domain.QoSRule{}, err
	}
	if err := checkDuplicateRule(item, rule); err != nil {
		return domain.QoSRule{}, err
	}
	candidate := item
	candidate.Rules = append(slices.Clone(item.Rules), rule)
	slices.SortStableFunc(candidate.Rules, compareQoSRuleTypes)
	if err := s.checkQoSPolicyPorts(candidate); err != nil {
		return domain.QoSRule{}, err
	}
	if err := s.checkPlacementUsage(policyID, ruleType); err != nil {
		return domain.QoSRule{}, err
	}
	if rule.ID, err = s.allocateID(nil); err != nil {
		return domain.QoSRule{}, err
	}
	item.Rules = append(item.Rules, rule)
	slices.SortStableFunc(item.Rules, compareQoSRuleTypes)
	s.revise(&item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return rule, nil
}

func (s *Service) GetQoSRule(projectID, policyID, ruleType, ruleID string) (domain.QoSRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, err := s.visibleQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSRule{}, err
	}
	index, err := ruleIndex(item, ruleType, ruleID)
	if err != nil {
		return domain.QoSRule{}, err
	}
	return item.Rules[index], nil
}

func (s *Service) ListQoSRulesPage(
	projectID, policyID, ruleType string, filter QoSRuleListFilter, options PageOptions,
) (Page[domain.QoSRule], error) {
	s.mu.RLock()
	item, err := s.visibleQoSPolicy(projectID, policyID)
	s.mu.RUnlock()
	if err != nil {
		return Page[domain.QoSRule]{}, err
	}
	var marker *domain.QoSRule
	if index, err := ruleIndex(item, ruleType, options.Marker); err == nil && options.Limit > 0 {
		found := item.Rules[index]
		marker = &found
	}
	rules := slices.DeleteFunc(item.Rules, func(rule domain.QoSRule) bool {
		return rule.Type != ruleType || !filter.matches(rule)
	})
	return paginate(rules, options, marker, qosRuleSortFields,
		func(rule domain.QoSRule) string { return rule.ID }), nil
}

func (s *Service) UpdateQoSRule(
	projectID, policyID, ruleType, ruleID string, changes QoSRuleUpdate, ifMatch ...*RevisionMatch,
) (domain.QoSRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return domain.QoSRule{}, err
	}
	if err := checkRateConflict(item, changes); err != nil {
		return domain.QoSRule{}, err
	}
	index, err := ruleIndex(item, ruleType, ruleID)
	if err != nil {
		return domain.QoSRule{}, err
	}
	before := item.Rules[index]
	rule := before
	changes.Apply(&rule)
	if err := checkPacketRateDirections(item, rule); err != nil {
		return domain.QoSRule{}, err
	}
	if err := checkDuplicateRule(item, rule); err != nil {
		return domain.QoSRule{}, err
	}
	if err := s.checkQoSPolicyPorts(item); err != nil {
		return domain.QoSRule{}, err
	}
	if err := s.checkPlacementUsage(policyID, ruleType); err != nil {
		return domain.QoSRule{}, err
	}
	if changes != (QoSRuleUpdate{}) {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.QoSRule{}, err
		}
	}
	item.Rules[index] = rule
	s.reviseIfChanged(before, rule, &item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return rule, nil
}

func (s *Service) DeleteQoSRule(projectID, policyID, ruleType, ruleID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, err := s.ownedQoSPolicy(projectID, policyID)
	if err != nil {
		return err
	}
	index, err := ruleIndex(item, ruleType, ruleID)
	if err != nil {
		return err
	}
	if err := s.checkPlacementUsage(policyID, ruleType); err != nil {
		return err
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	item.Rules = slices.Delete(item.Rules, index, index+1)
	s.revise(&item.StandardAttributes)
	s.qosPolicies[policyID] = item
	return nil
}
