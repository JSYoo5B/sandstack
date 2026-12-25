package loadbalancer

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type L7RuleCreate struct {
	Settings
	Type        string
	CompareType string
	Key         string
	Value       string
	Invert      bool
}

// L7RuleUpdate changes a rule; nil leaves a field alone.
type L7RuleUpdate struct {
	SettingsUpdate
	Type        *string
	CompareType *string
	Key         *string
	Value       *string
	Invert      *bool
}

// checkL7Rules checks the rules that come with a policy.
func checkL7Rules(rules []L7RuleCreate) error {
	for _, rule := range rules {
		if err := checkL7Rule(rule.definition()); err != nil {
			return err
		}
	}
	return nil
}

func (r L7RuleCreate) definition() domain.L7Rule {
	return domain.L7Rule{
		Type: r.Type, CompareType: r.CompareType, Key: r.Key, Value: r.Value, Invert: r.Invert,
	}
}

func tooManyRules(policyID string) error {
	return refuse(KindConflict, "Too many rules on L7 policy %s", policyID)
}

func (s *Service) ListL7Rules(caller Credentials, policyID string) ([]domain.L7Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, found := s.l7Policies[policyID]
	if !found {
		return nil, notFound(l7PolicyResource, policyID)
	}
	if err := s.policy.authorize(caller, l7RulePolicy+actionGetAll, policy.ProjectID); err != nil {
		return nil, err
	}
	return s.viewL7Rules(policyID), nil
}

func (s *Service) GetL7Rule(caller Credentials, policyID, id string) (domain.L7Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rule, _, err := s.l7RuleFor(caller, policyID, id, actionGetOne)
	if err != nil {
		return domain.L7Rule{}, err
	}
	return *rule, nil
}

func (s *Service) l7RuleFor(
	caller Credentials, policyID, id, action string,
) (*domain.L7Rule, *domain.L7Policy, error) {
	rule, found := s.l7Rules[id]
	if !found {
		return nil, nil, notFound(l7RuleResource, id)
	}
	if rule.PolicyID != policyID {
		// Octavia spells the name differently here.
		return nil, nil, notFound("L7Rule", id)
	}
	return rule, s.l7Policies[policyID], s.policy.authorize(caller, l7RulePolicy+action, rule.ProjectID)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/l7rule.py
func (s *Service) CreateL7Rule(caller Credentials, policyID string, request L7RuleCreate) (domain.L7Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, found := s.l7Policies[policyID]
	if !found {
		return domain.L7Rule{}, notFound(l7PolicyResource, policyID)
	}
	if err := s.policy.authorize(caller, l7RulePolicy+actionPost, policy.ProjectID); err != nil {
		return domain.L7Rule{}, err
	}
	if err := checkL7Rule(request.definition()); err != nil {
		return domain.L7Rule{}, err
	}
	if len(s.l7RulesOf(policyID)) >= domain.MaxL7Rules {
		return domain.L7Rule{}, tooManyRules(policyID)
	}
	if err := s.checkQuota(policy.ProjectID, l7RuleResource, 1); err != nil {
		return domain.L7Rule{}, err
	}
	balancerID, err := s.lockL7Policy(policy)
	if err != nil {
		return domain.L7Rule{}, err
	}
	s.occupyL7Rule(policy.ProjectID)
	rule := s.addL7Rule(policy, request)
	s.start(balancerID, &rule.Resource)
	view := *rule
	s.settle(balancerID)
	return view, nil
}

func (s *Service) addL7Rule(policy *domain.L7Policy, request L7RuleCreate) *domain.L7Rule {
	rule := request.definition()
	rule.Resource, rule.PolicyID = s.newResource(policy.ProjectID, request.Settings), policy.ID
	s.l7Rules[rule.ID] = &rule
	s.children.l7Rules.add(policy.ID, &rule)
	return &rule
}

// lockL7Policy locks a policy with its listener and load balancer for a change
// to one of its rules. It returns the load balancer's ID.
func (s *Service) lockL7Policy(policy *domain.L7Policy) (string, error) {
	if !policy.ProvisioningStatus.Mutable() {
		return "", immutable("L7Policy", policy.ID)
	}
	listener := s.listeners[policy.ListenerID]
	if err := s.lockBalancer(listener.LoadBalancerID, listener); err != nil {
		return "", err
	}
	policy.ProvisioningStatus = domain.ProvisioningUpdate
	return listener.LoadBalancerID, nil
}

func (s *Service) UpdateL7Rule(
	caller Credentials, policyID, id string, update L7RuleUpdate,
) (domain.L7Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rule, policy, err := s.l7RuleFor(caller, policyID, id, actionPut)
	if err != nil {
		return domain.L7Rule{}, err
	}
	changed := *rule
	update.SettingsUpdate.apply(&changed.Resource)
	set(&changed.Type, update.Type)
	set(&changed.CompareType, update.CompareType)
	set(&changed.Key, update.Key)
	set(&changed.Value, update.Value)
	set(&changed.Invert, update.Invert)
	if err := checkL7Rule(changed); err != nil {
		return domain.L7Rule{}, err
	}
	balancerID, err := s.lockL7Policy(policy)
	if err != nil {
		return domain.L7Rule{}, err
	}
	switch changed.Type {
	case domain.RuleHostName, domain.RulePath, domain.RuleFileType:
		changed.Key = ""
	}
	changed.ProvisioningStatus, changed.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	*rule = changed
	s.start(balancerID, &rule.Resource)
	s.settle(balancerID)
	return changed, nil
}

func (s *Service) DeleteL7Rule(caller Credentials, policyID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rule, policy, err := s.l7RuleFor(caller, policyID, id, actionDelete)
	if err != nil {
		return err
	}
	balancerID, err := s.lockL7Policy(policy)
	if err != nil {
		return err
	}
	rule.ProvisioningStatus = domain.ProvisioningDelete
	s.start(balancerID, &rule.Resource)
	s.settle(balancerID)
	return nil
}

func (s *Service) removeL7Rule(rule *domain.L7Rule) {
	s.children.l7Rules.remove(rule.PolicyID, func(r *domain.L7Rule) bool { return r == rule })
	s.forget(rule.ID)
	delete(s.l7Rules, rule.ID)
}

func (s *Service) l7RulesOf(policyID string) []*domain.L7Rule {
	return s.children.l7Rules.of(policyID)
}
