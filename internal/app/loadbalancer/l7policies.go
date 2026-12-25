package loadbalancer

import (
	"cmp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type L7PolicyCreate struct {
	Settings
	ListenerID     string
	Action         string
	RedirectPoolID string
	// RedirectPool names or defines a pool of a fully populated create.
	RedirectPool     *PoolCreate
	RedirectURL      string
	RedirectPrefix   string
	RedirectHTTPCode int
	// Position is where the policy goes among the listener's policies. Zero or
	// a position past the end appends it.
	Position int
	Rules    []L7RuleCreate
}

// L7PolicyUpdate changes a policy; nil leaves a field alone and an empty value
// clears it.
type L7PolicyUpdate struct {
	SettingsUpdate
	Action           *string
	RedirectPoolID   *string
	RedirectURL      *string
	RedirectPrefix   *string
	RedirectHTTPCode *int
	Position         Field[int]
}

// redirect holds the attributes of a request that depend on each other.
type redirect struct {
	action, poolID, url, prefix *string
	code                        *int
}

func given(value *string) bool { return value != nil && *value != "" }

// settle checks the attributes and clears those the action does not use. The
// target wins over a different action in the same request.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/validate.py
func (r *redirect) settle() error {
	none, noCode := "", 0
	if r.action != nil {
		switch *r.action {
		case domain.ActionReject:
			r.url, r.poolID = &none, &none
		case domain.ActionRedirectToURL:
			if !given(r.url) {
				return invalidPolicy("redirect_url must not be None")
			}
			r.poolID = &none
		case domain.ActionRedirectToPool:
			if !given(r.poolID) {
				return invalidPolicy("redirect_pool_id or redirect_pool must not be None")
			}
			r.url = &none
		case domain.ActionRedirectPrefix:
			if !given(r.prefix) {
				return invalidPolicy("redirect_prefix must not be None")
			}
		default:
			return refuse(KindInvalid, "Invalid L7 Policy action specified: %s", cmp.Or(*r.action, "None"))
		}
	}
	if given(r.poolID) && (given(r.url) || given(r.prefix)) {
		return invalidPolicy("Cannot specify redirect_pool_id and redirect_url or redirect_prefix at the same time")
	}
	action := ""
	switch {
	case given(r.poolID):
		action = domain.ActionRedirectToPool
		r.url, r.prefix, r.code = &none, &none, &noCode
	case given(r.url):
		action = domain.ActionRedirectToURL
		r.poolID, r.prefix = &none, &none
	case given(r.prefix):
		action = domain.ActionRedirectPrefix
		r.poolID, r.url = &none, &none
	default:
		return nil
	}
	r.action = &action
	if action != domain.ActionRedirectToPool && (r.code == nil || *r.code == 0) {
		code := domain.DefaultRedirectHTTPCode
		r.code = &code
	}
	return nil
}

func (r *redirect) apply(policy *domain.L7Policy) {
	set(&policy.Action, r.action)
	set(&policy.RedirectPoolID, r.poolID)
	set(&policy.RedirectURL, r.url)
	set(&policy.RedirectPrefix, r.prefix)
	set(&policy.RedirectHTTPCode, r.code)
}

func invalidPolicy(message string) error {
	return refuse(KindInvalid, "Invalid L7 Policy arguments: %s", message)
}

func (s *Service) ListL7Policies(caller Credentials, projectID string) ([]L7PolicyView, error) {
	scope, err := s.policy.listScope(caller, l7PolicyPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	views := []L7PolicyView{}
	for _, policy := range inOrder(s, s.l7Policies, func(p *domain.L7Policy) bool {
		return scope == "" || p.ProjectID == scope
	}) {
		views = append(views, s.viewL7Policy(policy))
	}
	return views, nil
}

func (s *Service) GetL7Policy(caller Credentials, id string) (L7PolicyView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.l7PolicyFor(caller, id, actionGetOne)
	if err != nil {
		return L7PolicyView{}, err
	}
	return s.viewL7Policy(policy), nil
}

func (s *Service) l7PolicyFor(caller Credentials, id, action string) (*domain.L7Policy, error) {
	policy, found := s.l7Policies[id]
	if !found {
		return nil, notFound(l7PolicyResource, id)
	}
	return policy, s.policy.authorize(caller, l7PolicyPolicy+action, policy.ProjectID)
}

// HasL7Policy reports whether a policy exists. Octavia looks the policy of a
// rule path up before it reads the request.
func (s *Service) HasL7Policy(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.l7Policies[id]
	return found
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/l7policy.py
func (s *Service) CreateL7Policy(caller Credentials, request L7PolicyCreate) (L7PolicyView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	listener, found := s.listeners[request.ListenerID]
	if !found {
		return L7PolicyView{}, notFound(listenerResource, request.ListenerID)
	}
	if err := s.policy.authorize(caller, l7PolicyPolicy+actionPost, listener.ProjectID); err != nil {
		return L7PolicyView{}, err
	}
	if listener.Protocol == domain.ProtocolPrometheus {
		return L7PolicyView{}, noChildren()
	}
	if err := s.checkRedirectPool(listener, request.RedirectPoolID); err != nil {
		return L7PolicyView{}, err
	}
	if err := s.checkQuota(listener.ProjectID, l7PolicyResource, 1); err != nil {
		return L7PolicyView{}, err
	}
	target := request.redirect()
	if err := target.settle(); err != nil {
		return L7PolicyView{}, err
	}
	if len(request.Rules) > domain.MaxL7Rules {
		return L7PolicyView{}, tooManyRules(s.newID())
	}
	if err := checkL7Rules(request.Rules); err != nil {
		return L7PolicyView{}, err
	}
	if err := s.mutableBalancer(listener.LoadBalancerID); err != nil {
		return L7PolicyView{}, err
	}
	if len(request.Rules) > 0 {
		return L7PolicyView{}, inlineChildren()
	}
	if err := s.checkPoolPlacement(listener, target); err != nil {
		return L7PolicyView{}, err
	}
	if listener.Protocol != domain.ProtocolHTTP && listener.Protocol != domain.ProtocolTerminatedHTTPS {
		return L7PolicyView{}, unsupported(listener.Protocol + " protocol listeners do not support L7 policies")
	}
	if err := s.lockBalancer(listener.LoadBalancerID, listener); err != nil {
		return L7PolicyView{}, err
	}
	s.occupyL7Policy(listener.ProjectID)
	policy := s.addL7Policy(listener, request, target)
	s.start(listener.LoadBalancerID, &policy.Resource)
	view := s.viewL7Policy(policy)
	s.settle(listener.LoadBalancerID)
	return view, nil
}

func (r L7PolicyCreate) redirect() redirect {
	return redirect{
		action: &r.Action, poolID: &r.RedirectPoolID, url: &r.RedirectURL, prefix: &r.RedirectPrefix,
		code: &r.RedirectHTTPCode,
	}
}

// inlineChildren refuses children that only a whole tree may contain. Octavia
// passes them to its database layer as they are, which fails.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py
func inlineChildren() error {
	return refuse(KindDriver, "'dict' object has no attribute '_sa_instance_state'")
}

func (s *Service) checkRedirectPool(listener *domain.Listener, poolID string) error {
	if poolID == "" {
		return nil
	}
	pool, found := s.pools[poolID]
	if !found {
		return notFound(poolResource, poolID)
	}
	return checkProtocols(listener.Protocol, pool.Protocol)
}

// checkPoolPlacement refuses a pool of another load balancer. Octavia notices
// it only after it has locked the load balancer.
func (s *Service) checkPoolPlacement(listener *domain.Listener, target redirect) error {
	if given(target.poolID) && s.pools[*target.poolID].LoadBalancerID != listener.LoadBalancerID {
		return notFound(poolResource, *target.poolID)
	}
	return nil
}

func (s *Service) addL7Policy(listener *domain.Listener, request L7PolicyCreate, target redirect) *domain.L7Policy {
	policy := &domain.L7Policy{
		Resource: s.newResource(listener.ProjectID, request.Settings), ListenerID: listener.ID,
	}
	s.retarget(policy, target)
	s.l7Policies[policy.ID] = policy
	s.children.l7Policies.add(listener.ID, policy)
	s.placeL7Policy(policy, request.Position)
	return policy
}

// populateL7Policy creates a policy of a whole tree with its rules. Octavia
// checks neither quotas nor the pool's protocol here.
func (s *Service) populateL7Policy(listener *domain.Listener, request L7PolicyCreate) error {
	target := request.redirect()
	if err := target.settle(); err != nil {
		return err
	}
	policy := s.addL7Policy(listener, request, target)
	if len(request.Rules) > domain.MaxL7Rules {
		return tooManyRules(policy.ID)
	}
	if err := checkL7Rules(request.Rules); err != nil {
		return err
	}
	for _, rule := range request.Rules {
		s.addL7Rule(policy, rule)
	}
	return nil
}

func (s *Service) placeL7Policy(policy *domain.L7Policy, position int) {
	placed := slices.DeleteFunc(s.l7PoliciesOf(policy.ListenerID), func(other *domain.L7Policy) bool {
		return other.ID == policy.ID
	})
	index := len(placed)
	if position > 0 {
		index = min(position-1, index)
	}
	renumber(slices.Insert(placed, index, policy))
}

func renumber(policies []*domain.L7Policy) {
	for i, policy := range policies {
		policy.Position = i + 1
	}
}

func (s *Service) UpdateL7Policy(caller Credentials, id string, update L7PolicyUpdate) (L7PolicyView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.l7PolicyFor(caller, id, actionPut)
	if err != nil {
		return L7PolicyView{}, err
	}
	target := redirect{
		action: update.Action, poolID: update.RedirectPoolID, url: update.RedirectURL,
		prefix: update.RedirectPrefix, code: update.RedirectHTTPCode,
	}
	if err := target.settle(); err != nil {
		return L7PolicyView{}, err
	}
	if update == (L7PolicyUpdate{}) {
		return L7PolicyView{}, invalidPolicy("Invalid update options")
	}
	listener := s.listeners[policy.ListenerID]
	if given(target.poolID) {
		if err := s.checkRedirectPool(listener, *target.poolID); err != nil {
			return L7PolicyView{}, err
		}
	}
	if err := s.mutableBalancer(listener.LoadBalancerID); err != nil {
		return L7PolicyView{}, err
	}
	if err := s.checkPoolPlacement(listener, target); err != nil {
		return L7PolicyView{}, err
	}
	if err := s.lockBalancer(listener.LoadBalancerID, listener); err != nil {
		return L7PolicyView{}, err
	}
	if target.action != nil && *target.action == domain.ActionReject {
		none, noCode := "", 0
		target.prefix, target.code = &none, &noCode
	}
	update.apply(&policy.Resource)
	s.retarget(policy, target)
	if update.Position.Value != nil {
		s.placeL7Policy(policy, *update.Position.Value)
	}
	policy.ProvisioningStatus, policy.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	s.start(listener.LoadBalancerID, &policy.Resource)
	view := s.viewL7Policy(policy)
	s.settle(listener.LoadBalancerID)
	return view, nil
}

func (s *Service) DeleteL7Policy(caller Credentials, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.l7PolicyFor(caller, id, actionDelete)
	if err != nil {
		return err
	}
	listener := s.listeners[policy.ListenerID]
	if err := s.lockBalancer(listener.LoadBalancerID, listener); err != nil {
		return err
	}
	policy.ProvisioningStatus = domain.ProvisioningDelete
	s.start(listener.LoadBalancerID, &policy.Resource)
	s.settle(listener.LoadBalancerID)
	return nil
}

func (s *Service) removeL7Policy(policy *domain.L7Policy) {
	s.dropL7Policy(policy)
	s.children.l7Policies.remove(policy.ListenerID, func(p *domain.L7Policy) bool { return p == policy })
	renumber(s.l7PoliciesOf(policy.ListenerID))
}

// dropL7Policy leaves the list of the listener's policies to the caller.
func (s *Service) dropL7Policy(policy *domain.L7Policy) {
	for _, rule := range s.l7RulesOf(policy.ID) {
		s.removeL7Rule(rule)
	}
	s.untarget(policy)
	s.forget(policy.ID)
	delete(s.l7Policies, policy.ID)
}

// l7PoliciesOf returns the policies of a listener in the order they apply.
func (s *Service) l7PoliciesOf(listenerID string) []*domain.L7Policy {
	policies := s.children.l7Policies.of(listenerID)
	slices.SortStableFunc(policies, func(a, b *domain.L7Policy) int { return cmp.Compare(a.Position, b.Position) })
	return policies
}

// redirects reports whether a policy sends requests to its pool, which takes
// at least one rule.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py#L633-L647
func (s *Service) redirects(policy *domain.L7Policy) bool {
	return policy.Enabled && policy.RedirectPoolID != "" && len(s.children.l7Rules[policy.ID]) > 0
}

// poolsUsedBy returns the pools a listener sends requests to, its default pool
// first.
func (s *Service) poolsUsedBy(listener *domain.Listener) []string {
	pools := []string{}
	if listener.DefaultPoolID != "" {
		pools = append(pools, listener.DefaultPoolID)
	}
	for _, policy := range s.l7PoliciesOf(listener.ID) {
		if s.redirects(policy) && !slices.Contains(pools, policy.RedirectPoolID) {
			pools = append(pools, policy.RedirectPoolID)
		}
	}
	return pools
}
