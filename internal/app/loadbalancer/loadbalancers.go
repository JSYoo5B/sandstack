package loadbalancer

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// LoadBalancerCreate holds a create request, including the listeners and pools
// of a fully populated one.
type LoadBalancerCreate struct {
	Settings
	ProjectID        string
	VIP              VIPRequest
	AdditionalVIPs   []domain.AdditionalVIP
	Provider         Field[string]
	FlavorID         Field[string]
	AvailabilityZone Field[string]
	Listeners        []ListenerCreate
	Pools            []PoolCreate
}

type LoadBalancerUpdate struct {
	SettingsUpdate
	QoSPolicyID      *string
	SecurityGroupIDs *[]string
}

func (s *Service) viewer(caller Credentials) Viewer {
	return Viewer{ProjectID: caller.ProjectID, Admin: s.policy.isAdmin(caller)}
}

// ListLoadBalancers returns the load balancers of a project in creation order.
// An empty project means every project for callers that may see them all.
func (s *Service) ListLoadBalancers(caller Credentials, projectID string) ([]LoadBalancerView, error) {
	scope, err := s.policy.listScope(caller, balancerPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	views := []LoadBalancerView{}
	for _, balancer := range inOrder(s, s.balancers, func(b *domain.LoadBalancer) bool {
		return scope == "" || b.ProjectID == scope
	}) {
		views = append(views, s.viewBalancer(balancer))
	}
	return views, nil
}

func (s *Service) GetLoadBalancer(caller Credentials, id string) (LoadBalancerView, error) {
	return s.readBalancer(caller, id, actionGetOne)
}

func (s *Service) LoadBalancerStatus(caller Credentials, id string) (LoadBalancerView, error) {
	return s.readBalancer(caller, id, actionStatus)
}

// LoadBalancerStats adds up the statistics of the listeners.
func (s *Service) LoadBalancerStats(caller Credentials, id string) (domain.Statistics, error) {
	balancer, err := s.readBalancer(caller, id, actionStats)
	total := domain.Statistics{}
	for _, listener := range balancer.Listeners {
		total = total.Plus(listener.Statistics)
	}
	return total, err
}

func (s *Service) readBalancer(caller Credentials, id, action string) (LoadBalancerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	balancer, err := s.balancerFor(caller, id, action)
	if err != nil {
		return LoadBalancerView{}, err
	}
	return s.viewBalancer(balancer), nil
}

func (s *Service) balancerFor(caller Credentials, id, action string) (*domain.LoadBalancer, error) {
	balancer, found := s.balancers[id]
	if !found {
		return nil, notFound(balancerResource, id)
	}
	return balancer, s.policy.authorize(caller, balancerPolicy+action, balancer.ProjectID)
}

func (s *Service) CreateLoadBalancer(caller Credentials, request LoadBalancerCreate) (LoadBalancerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	projectID := request.ProjectID
	if projectID == "" {
		projectID = caller.ProjectID
	}
	if projectID == "" {
		return LoadBalancerView{}, invalid("Missing project ID in request where one is required. " +
			"An administrator should check the keystone settings in the Octavia configuration.")
	}
	if err := s.policy.authorize(caller, balancerPolicy+actionPost, projectID); err != nil {
		return LoadBalancerView{}, err
	}
	if request.VIP.SecurityGroupIDs != nil {
		err := s.policy.authorize(caller, balancerPolicy+actionPost+securityGroupsPart, projectID)
		if err != nil {
			return LoadBalancerView{}, err
		}
	}
	vip, err := s.resolveVIP(s.viewer(caller), request.VIP, request.AdditionalVIPs)
	if err != nil {
		return LoadBalancerView{}, err
	}
	provider, err := s.selectProvider(request)
	if err != nil {
		return LoadBalancerView{}, err
	}
	if err := s.checkQuota(projectID, balancerResource, 1); err != nil {
		return LoadBalancerView{}, err
	}
	vip.Direct, err = s.applyOfferings(provider, request, vip)
	if err != nil {
		return LoadBalancerView{}, err
	}

	balancer := &domain.LoadBalancer{
		Resource: s.newResource(projectID, request.Settings),
		Provider: provider, VIP: vip, AdditionalVIPs: slices.Clone(request.AdditionalVIPs),
	}
	set(&balancer.FlavorID, request.FlavorID.Value)
	set(&balancer.AvailabilityZone, request.AvailabilityZone.Value)
	s.balancers[balancer.ID] = balancer
	err = s.allocateVIP(balancer)
	if err == nil {
		err = s.populate(caller, balancer, request.Listeners, request.Pools)
	}
	if err != nil {
		s.discard(balancer)
		return LoadBalancerView{}, err
	}
	work := operation{rebuildsPort: true}
	if !balancer.VIP.OwnsPort && len(balancer.VIP.SecurityGroupIDs) > 0 {
		work.portChange.SecurityGroupIDs = &balancer.VIP.SecurityGroupIDs
	}
	s.pending[balancer.ID] = work
	view := s.viewBalancer(balancer)
	s.settle(balancer.ID)
	return view, nil
}

// populate creates the pools and then the listeners of a create request.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/load_balancer.py
func (s *Service) populate(
	caller Credentials, balancer *domain.LoadBalancer, listeners []ListenerCreate, pools []PoolCreate,
) error {
	pools = slices.Clone(pools)
	required := []string{}
	for _, pool := range inlinePools(listeners) {
		switch {
		case pool.Name == "":
			return invalid("Pools must be named when creating a fully populated loadbalancer.")
		case pool.Reference:
			required = append(required, pool.Name)
		default:
			pools = append(pools, *pool)
		}
	}
	defined := make(map[string]bool)
	for _, pool := range pools {
		if defined[pool.Name] {
			return invalid("Pool names must be unique when creating a fully populated loadbalancer.")
		}
		defined[pool.Name] = true
	}
	for _, name := range required {
		if !defined[name] {
			return invalid("Pool '%s' was referenced but no full definition was found.", name)
		}
	}
	viewer := s.viewer(caller)
	for _, pool := range pools {
		for _, member := range pool.Members {
			if err := s.checkMemberSubnet(viewer, member.SubnetID); err != nil {
				return err
			}
		}
	}
	if err := s.checkQuota(balancer.ProjectID, poolResource, len(pools)); err != nil {
		return err
	}
	tls, poolIDs := s.newTLSCheck(caller), make(map[string]string)
	for _, request := range pools {
		pool, err := s.populatePool(tls, balancer, request)
		if err != nil {
			return err
		}
		poolIDs[pool.Name] = pool.ID
	}
	if err := s.checkQuota(balancer.ProjectID, listenerResource, len(listeners)); err != nil {
		return err
	}
	for _, request := range listeners {
		if request.DefaultPool != nil {
			request.DefaultPoolID = poolIDs[request.DefaultPool.Name]
		}
		if err := s.checkDefaultPool(balancer.ID, request.DefaultPoolID, request.Protocol); err != nil {
			return err
		}
		listener, err := s.addListener(tls, balancer, request)
		if err != nil {
			return err
		}
		if listener.Protocol == domain.ProtocolPrometheus && len(request.L7Policies) > 0 {
			return noChildren()
		}
		for _, policy := range request.L7Policies {
			if policy.RedirectPool != nil {
				policy.RedirectPoolID = poolIDs[policy.RedirectPool.Name]
			}
			if err := s.populateL7Policy(listener, policy); err != nil {
				return err
			}
		}
	}
	return nil
}

// inlinePools returns the pools that the listeners of a create request and
// their L7 policies name or define.
func inlinePools(listeners []ListenerCreate) []*PoolCreate {
	pools := []*PoolCreate{}
	for _, listener := range listeners {
		pools = append(pools, listener.DefaultPool)
		for _, policy := range listener.L7Policies {
			pools = append(pools, policy.RedirectPool)
		}
	}
	return slices.DeleteFunc(pools, func(pool *PoolCreate) bool { return pool == nil })
}

func (s *Service) populatePool(
	tls *tlsCheck, balancer *domain.LoadBalancer, request PoolCreate,
) (*domain.Pool, error) {
	for _, attribute := range []struct{ name, value string }{
		{"protocol", request.Protocol}, {"lb_algorithm", request.Algorithm},
	} {
		if attribute.value == "" {
			return nil, invalid("Pool definition for '%s' missing required attribute: %s", request.Name, attribute.name)
		}
	}
	pool, err := s.addPool(tls, balancer, request)
	if err != nil {
		return nil, err
	}
	if request.Monitor != nil {
		if err := s.checkQuota(balancer.ProjectID, monitorResource, 1); err != nil {
			return nil, err
		}
		if _, err := s.addMonitor(pool, *request.Monitor); err != nil {
			return nil, err
		}
		if err := checkMonitorProtocol(request.Monitor.Type, &request.Monitor.Delay, pool.Protocol); err != nil {
			return nil, err
		}
	}
	if err := s.checkQuota(balancer.ProjectID, memberResource, len(request.Members)); err != nil {
		return nil, err
	}
	for _, member := range request.Members {
		if err := checkReservedAddress(member.Address); err != nil {
			return nil, err
		}
		if err := s.checkDirectMember(pool, member); err != nil {
			return nil, err
		}
		if err := s.checkMemberUnique(pool.ID, member); err != nil {
			return nil, err
		}
		s.addMember(pool, member, domain.OperatingNoMonitor)
	}
	return pool, nil
}

func (s *Service) UpdateLoadBalancer(
	caller Credentials, id string, update LoadBalancerUpdate,
) (LoadBalancerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	balancer, err := s.balancerFor(caller, id, actionPut)
	if err != nil {
		return LoadBalancerView{}, err
	}
	if update.SecurityGroupIDs != nil {
		err := s.policy.authorize(caller, balancerPolicy+actionPut+securityGroupsPart, balancer.ProjectID)
		if err != nil {
			return LoadBalancerView{}, err
		}
	}
	viewer := s.viewer(caller)
	if policyID := update.QoSPolicyID; policyID != nil && *policyID != "" && *policyID != balancer.VIP.QoSPolicyID &&
		!s.networking.HasQoSPolicy(viewer, *policyID) {
		return LoadBalancerView{}, subresourceNotFound("qos_policy", *policyID)
	}
	if update.SecurityGroupIDs != nil {
		if err := s.checkSecurityGroups(viewer, *update.SecurityGroupIDs); err != nil {
			return LoadBalancerView{}, err
		}
	}
	if groups := update.SecurityGroupIDs; balancer.VIP.Direct && groups != nil && len(*groups) > 0 {
		return LoadBalancerView{}, directSecurityGroups()
	}
	if !balancer.ProvisioningStatus.Mutable() {
		return LoadBalancerView{}, invalidState(balancer)
	}
	update.apply(&balancer.Resource)
	set(&balancer.VIP.QoSPolicyID, update.QoSPolicyID)
	set(&balancer.VIP.SecurityGroupIDs, update.SecurityGroupIDs)
	balancer.ProvisioningStatus, balancer.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	s.pending[id] = operation{portChange: VIPPortChange{
		QoSPolicyID: update.QoSPolicyID, SecurityGroupIDs: update.SecurityGroupIDs,
	}}
	view := s.viewBalancer(balancer)
	s.settle(id)
	return view, nil
}

func (s *Service) DeleteLoadBalancer(caller Credentials, id string, cascade bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	balancer, err := s.balancerFor(caller, id, actionDelete)
	if err != nil {
		return err
	}
	if !cascade && len(s.listenersOf(id))+len(s.poolsOf(id)) > 0 {
		return invalid("Cannot delete Load Balancer %s - it has children", id)
	}
	return s.replace(balancer, domain.ProvisioningDelete, operation{})
}

func (s *Service) FailoverLoadBalancer(caller Credentials, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	balancer, err := s.balancerFor(caller, id, actionFailover)
	if err != nil {
		return err
	}
	work := operation{failover: true, rebuildsPort: true}
	if len(balancer.VIP.SecurityGroupIDs) > 0 {
		work.portChange.SecurityGroupIDs = &balancer.VIP.SecurityGroupIDs
	}
	if balancer.VIP.QoSPolicyID != "" {
		work.portChange.QoSPolicyID = &balancer.VIP.QoSPolicyID
	}
	return s.replace(balancer, domain.ProvisioningUpdate, work)
}

// replace starts work that is also allowed on a load balancer in ERROR.
func (s *Service) replace(
	balancer *domain.LoadBalancer, status domain.ProvisioningStatus, work operation,
) error {
	if !balancer.ProvisioningStatus.Deletable() {
		return invalidState(balancer)
	}
	balancer.ProvisioningStatus, balancer.UpdatedAt = status, s.now().UTC()
	s.pending[balancer.ID] = work
	s.settle(balancer.ID)
	return nil
}

func invalidState(balancer *domain.LoadBalancer) error {
	return refuse(KindConflict, "Invalid state %s of loadbalancer resource %s",
		balancer.ProvisioningStatus, balancer.ID)
}
