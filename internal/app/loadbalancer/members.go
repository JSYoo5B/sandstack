package loadbalancer

import (
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type MemberCreate struct {
	Settings
	Address        string
	ProtocolPort   int
	Weight         int
	Backup         bool
	SubnetID       string
	MonitorAddress string
	MonitorPort    int
	RequestSRIOV   bool
	// NameGiven, SubnetGiven, and TagsGiven tell a batch update which fields of
	// an existing member the request replaces. The other fields have defaults
	// that a batch update applies.
	NameGiven   bool
	SubnetGiven bool
	TagsGiven   bool
}

type MemberUpdate struct {
	SettingsUpdate
	Weight         *int
	Backup         *bool
	MonitorAddress *string
	MonitorPort    *int
}

var reservedAddress = netip.MustParseAddr("169.254.169.254")

func checkReservedAddress(text string) error {
	if text == "" {
		return refuse(KindInternal, "None does not appear to be an IPv4 or IPv6 address")
	}
	if address, err := netip.ParseAddr(text); err == nil && address == reservedAddress {
		return invalidOption(reservedAddress, "member address")
	}
	return nil
}

func (s *Service) checkMemberSubnet(viewer Viewer, subnetID string) error {
	if subnetID == "" {
		return nil
	}
	if _, found := s.networking.Subnet(viewer, subnetID); !found {
		return subresourceNotFound("Subnet", subnetID)
	}
	return nil
}

func (s *Service) ListMembers(caller Credentials, poolID string) ([]domain.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.poolFor(caller, poolID, memberPolicy+actionGetAll); err != nil {
		return nil, err
	}
	members := []domain.Member{}
	for _, member := range s.membersOf(poolID) {
		members = append(members, *member)
	}
	return members, nil
}

func (s *Service) GetMember(caller Credentials, poolID, id string) (domain.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	member, _, err := s.memberFor(caller, poolID, id, actionGetOne)
	if err != nil {
		return domain.Member{}, err
	}
	return *member, nil
}

func (s *Service) memberFor(
	caller Credentials, poolID, id, action string,
) (*domain.Member, *domain.Pool, error) {
	if _, found := s.pools[poolID]; !found {
		return nil, nil, notFound(poolResource, poolID)
	}
	member, found := s.members[id]
	if !found {
		return nil, nil, notFound(memberResource, id)
	}
	if err := s.policy.authorize(caller, memberPolicy+action, member.ProjectID); err != nil {
		return nil, nil, err
	}
	if member.PoolID != poolID {
		return nil, nil, notFound(memberResource, id)
	}
	return member, s.pools[poolID], nil
}

// HasPool reports whether a pool exists. Octavia looks the pool of a member
// path up before it reads the request.
func (s *Service) HasPool(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.pools[id]
	return found
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/member.py
func (s *Service) CreateMember(caller Credentials, poolID string, request MemberCreate) (domain.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, err := s.poolFor(caller, poolID, memberPolicy+actionPost)
	if err != nil {
		return domain.Member{}, err
	}
	if err := checkReservedAddress(request.Address); err != nil {
		return domain.Member{}, err
	}
	if err := s.checkMemberSubnet(s.viewer(caller), request.SubnetID); err != nil {
		return domain.Member{}, err
	}
	if err := s.checkQuota(pool.ProjectID, memberResource, 1); err != nil {
		return domain.Member{}, err
	}
	if err := s.checkDirectMember(pool, request); err != nil {
		return domain.Member{}, err
	}
	if err := s.mutablePool(pool); err != nil {
		return domain.Member{}, err
	}
	if err := s.checkMemberUnique(pool.ID, request); err != nil {
		return domain.Member{}, err
	}
	if err := s.checkMemberFamily(pool, request.Address); err != nil {
		return domain.Member{}, err
	}
	status := domain.OperatingNoMonitor
	if s.monitorOf(pool.ID) != nil {
		status = domain.OperatingOffline
	}
	member := s.addMember(pool, request, status)
	if err := s.lockPool(pool); err != nil {
		return domain.Member{}, err
	}
	s.start(pool.LoadBalancerID, &member.Resource)
	view := *member
	s.settle(pool.LoadBalancerID)
	return view, nil
}

// checkMemberUnique applies the constraints of the member table.
func (s *Service) checkMemberUnique(poolID string, request MemberCreate) error {
	for _, member := range s.children.members[poolID] {
		if member.Address == request.Address && member.ProtocolPort == request.ProtocolPort {
			return refuse(KindConflict, "Another member on this pool is already using ip %s on protocol_port %d",
				request.Address, request.ProtocolPort)
		}
	}
	if request.ProtocolPort == 0 {
		return missingColumn()
	}
	return nil
}

// checkMemberFamily refuses a UDP or SCTP member that no VIP of the load
// balancer can reach. A pool without listeners accepts any address.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py
func (s *Service) checkMemberFamily(pool *domain.Pool, address string) error {
	if !domain.Datagram(pool.Protocol) || len(s.listenersUsing(pool.ID)) == 0 {
		return nil
	}
	if slices.ContainsFunc(s.balancers[pool.LoadBalancerID].VIPAddresses(), func(vip string) bool {
		return domain.IsIPv6(vip) == domain.IsIPv6(address)
	}) {
		return nil
	}
	return unsupported("This provider doesn't support mixing IPv4 and IPv6 addresses " +
		"for its VIP and members in " + pool.Protocol + " load balancers.")
}

// addMember expects that no member of the pool has the requested address and
// port.
func (s *Service) addMember(
	pool *domain.Pool, request MemberCreate, status domain.OperatingStatus,
) *domain.Member {
	member := &domain.Member{
		Resource: s.newResource(pool.ProjectID, request.Settings), PoolID: pool.ID,
		Address: request.Address, ProtocolPort: request.ProtocolPort, Weight: request.Weight,
		Backup: request.Backup, SubnetID: request.SubnetID,
		MonitorAddress: request.MonitorAddress, MonitorPort: request.MonitorPort,
		Direct: request.RequestSRIOV,
	}
	member.OperatingStatus = status
	s.members[member.ID] = member
	s.children.members.add(pool.ID, member)
	return member
}

func (s *Service) UpdateMember(
	caller Credentials, poolID, id string, update MemberUpdate,
) (domain.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	member, pool, err := s.memberFor(caller, poolID, id, actionPut)
	if err != nil {
		return domain.Member{}, err
	}
	if err := s.lockPool(pool); err != nil {
		return domain.Member{}, err
	}
	update.apply(&member.Resource)
	set(&member.Weight, update.Weight)
	set(&member.Backup, update.Backup)
	set(&member.MonitorAddress, update.MonitorAddress)
	set(&member.MonitorPort, update.MonitorPort)
	member.ProvisioningStatus, member.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	s.start(pool.LoadBalancerID, &member.Resource)
	view := *member
	s.settle(pool.LoadBalancerID)
	return view, nil
}

func (s *Service) DeleteMember(caller Credentials, poolID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	member, pool, err := s.memberFor(caller, poolID, id, actionDelete)
	if err != nil {
		return err
	}
	if err := s.lockPool(pool); err != nil {
		return err
	}
	member.ProvisioningStatus = domain.ProvisioningDelete
	s.start(pool.LoadBalancerID, &member.Resource)
	s.settle(pool.LoadBalancerID)
	return nil
}

type memberKey struct {
	address string
	port    int
}

// ReplaceMembers makes a pool's members match the request, matching them by
// address and port. With additive set it leaves the other members alone.
func (s *Service) ReplaceMembers(
	caller Credentials, poolID string, requests []MemberCreate, additive bool,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	actions := []string{actionPost, actionPut}
	if !additive {
		actions = append(actions, actionDelete)
	}
	pool, found := s.pools[poolID]
	if !found {
		return notFound(poolResource, poolID)
	}
	for _, action := range actions {
		if err := s.policy.authorize(caller, memberPolicy+action, pool.ProjectID); err != nil {
			return err
		}
	}
	if err := s.mutablePool(pool); err != nil {
		return err
	}
	current := make(map[memberKey]*domain.Member)
	for _, member := range s.membersOf(poolID) {
		current[memberKey{member.Address, member.ProtocolPort}] = member
	}
	seen := make(map[memberKey]bool)
	subnetIDs := []string{}
	added := []MemberCreate{}
	for _, request := range requests {
		key := memberKey{request.Address, request.ProtocolPort}
		member, exists := current[key]
		if exists && seen[key] {
			return invalid("Member must be updated only once in the same request.")
		}
		if !exists {
			if err := checkReservedAddress(request.Address); err != nil {
				return err
			}
			if seen[key] {
				return refuse(KindConflict, "Another member on this pool is already using ip %s on protocol_port %d",
					request.Address, request.ProtocolPort)
			}
			added = append(added, request)
		}
		seen[key] = true
		if request.SubnetID != "" && (!exists || request.SubnetID != member.SubnetID) {
			subnetIDs = append(subnetIDs, request.SubnetID)
		}
	}
	removed := []*domain.Member{}
	for _, member := range s.membersOf(poolID) {
		if !additive && !seen[memberKey{member.Address, member.ProtocolPort}] {
			removed = append(removed, member)
		}
	}
	if len(requests) == 0 && len(current) == 0 {
		return nil
	}
	if growth := len(added) - len(removed); growth > 0 {
		if err := s.checkQuota(pool.ProjectID, memberResource, growth); err != nil {
			return err
		}
	}
	viewer := s.viewer(caller)
	for _, subnetID := range subnetIDs {
		if err := s.checkMemberSubnet(viewer, subnetID); err != nil {
			return err
		}
	}
	for _, request := range added {
		if err := s.checkDirectMember(pool, request); err != nil {
			return err
		}
		if request.ProtocolPort == 0 {
			return missingColumn()
		}
	}
	checkedFamilies := make(map[bool]bool)
	for _, request := range requests {
		family := domain.IsIPv6(request.Address)
		if checkedFamilies[family] {
			continue
		}
		if err := s.checkMemberFamily(pool, request.Address); err != nil {
			return err
		}
		checkedFamilies[family] = true
	}
	if err := s.lockPool(pool); err != nil {
		return err
	}
	targets := []*domain.Resource{}
	for _, request := range requests {
		member, exists := current[memberKey{request.Address, request.ProtocolPort}]
		if exists {
			request.applyTo(member)
			member.ProvisioningStatus, member.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
			targets = append(targets, &member.Resource)
		}
	}
	for _, request := range added {
		member := s.addMember(pool, request, domain.OperatingNoMonitor)
		targets = append(targets, &member.Resource)
	}
	for _, member := range removed {
		member.ProvisioningStatus = domain.ProvisioningDelete
		targets = append(targets, &member.Resource)
	}
	// Without a target, as when an additive update names no member, there is no
	// child to fail, so the pool stands in for it.
	if len(targets) == 0 {
		targets = append(targets, &pool.Resource)
	}
	s.start(pool.LoadBalancerID, targets...)
	s.settle(pool.LoadBalancerID)
	return nil
}

func (r MemberCreate) applyTo(member *domain.Member) {
	if r.NameGiven {
		member.Name = r.Name
	}
	if r.TagsGiven {
		member.Tags = slices.Clone(r.Tags)
	}
	if r.SubnetGiven {
		member.SubnetID = r.SubnetID
	}
	member.Enabled, member.Weight, member.Backup = r.Enabled, r.Weight, r.Backup
	member.MonitorAddress, member.MonitorPort = r.MonitorAddress, r.MonitorPort
}
