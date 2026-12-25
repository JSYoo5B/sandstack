package network

import (
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrSubnetPoolNotFound              = errors.New("subnet pool not found")
	ErrSubnetPoolEmptyPrefixes         = errors.New("empty subnet pool prefix list")
	ErrSubnetPoolPrefixVersionMismatch = errors.New("cannot mix IPv4 and IPv6 prefixes in a subnet pool")
	ErrSubnetPoolDefaultExists         = errors.New("a default subnet pool already exists for the IP family")
	ErrSubnetPoolInUse                 = errors.New("subnet pool has existing allocations")
	ErrSubnetPoolPrefixesNotSuperset   = errors.New("existing prefixes must be a subset of the new prefixes")
	ErrSubnetPoolPrefixesInUse         = errors.New("one or more prefixes to be removed is in use by a subnet")
	ErrAddressScopePrefixConflict      = errors.New("subnet pools within an address scope must have unique prefixes")
	ErrNetworkAddressScopeAffinity     = errors.New("subnets on one network must share an address scope")
)

type SubnetPoolBoundsError struct {
	PrefixType     string
	PrefixLen      int
	BasePrefixType string
	BasePrefixLen  int
}

func (e *SubnetPoolBoundsError) Error() string { return "illegal subnet pool prefix bounds" }

type SubnetPoolAssociationError struct {
	SubnetPoolID   string
	AddressScopeID string
	IPVersion      int
}

func (e *SubnetPoolAssociationError) Error() string { return "illegal subnet pool association" }

type SubnetPoolSharedScopeUpdateError struct {
	SubnetPoolID   string
	AddressScopeID string
}

func (e *SubnetPoolSharedScopeUpdateError) Error() string {
	return "subnet pool associated with a shared address scope cannot be updated"
}

type SubnetPoolCreate struct {
	Name             string
	Description      string
	Prefixes         []netip.Prefix
	DefaultPrefixLen *int
	MinPrefixLen     *int
	MaxPrefixLen     *int
	DefaultQuota     *int
	Shared           bool
	IsDefault        bool
	AddressScopeID   string
}

type SubnetPoolUpdate struct {
	Name             *string
	Description      *string
	Prefixes         []netip.Prefix
	DefaultPrefixLen *int
	MinPrefixLen     *int
	MaxPrefixLen     *int
	DefaultQuota     *int
	IsDefault        *bool
	AddressScopeID   *string
}

type SubnetPoolListFilter struct {
	IDs             []string
	Names           []string
	Descriptions    []string
	Revisions       RevisionFilter
	ProjectIDs      []string
	TenantIDs       []string
	IPVersions      []string
	Shared          []bool
	IsDefault       []bool
	AddressScopeIDs []string
	DefaultQuotas   []string
	DefaultLengths  []string
	MinLengths      []string
	MaxLengths      []string
	Tags            TagFilter
	AllProjects     bool
}

func (f SubnetPoolListFilter) matches(pool domain.SubnetPool) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, pool.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, pool.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, pool.Description)) &&
		f.Revisions.matches(pool.StandardAttributes) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, pool.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, pool.ProjectID)) &&
		(len(f.IPVersions) == 0 || slices.Contains(f.IPVersions, strconv.Itoa(pool.IPVersion))) &&
		(len(f.Shared) == 0 || f.Shared[0] == pool.Shared) &&
		(len(f.IsDefault) == 0 || slices.Contains(f.IsDefault, pool.IsDefault)) &&
		(len(f.AddressScopeIDs) == 0 ||
			pool.AddressScopeID != "" && slices.Contains(f.AddressScopeIDs, pool.AddressScopeID)) &&
		(len(f.DefaultQuotas) == 0 || pool.DefaultQuota != nil && slices.Contains(f.DefaultQuotas, strconv.Itoa(*pool.DefaultQuota))) &&
		(len(f.DefaultLengths) == 0 || slices.Contains(f.DefaultLengths, strconv.Itoa(pool.DefaultPrefixLen))) &&
		(len(f.MinLengths) == 0 || slices.Contains(f.MinLengths, strconv.Itoa(pool.MinPrefixLen))) &&
		(len(f.MaxLengths) == 0 || slices.Contains(f.MaxLengths, strconv.Itoa(pool.MaxPrefixLen))) &&
		f.Tags.matches(pool.Tags)
}

func copySubnetPool(pool domain.SubnetPool) domain.SubnetPool {
	pool.Prefixes = slices.Clone(pool.Prefixes)
	pool.Tags = slices.Clone(pool.Tags)
	if pool.DefaultQuota != nil {
		quota := *pool.DefaultQuota
		pool.DefaultQuota = &quota
	}
	return pool
}

func prefixIPVersion(prefix netip.Prefix) int {
	if prefix.Addr().Is4() {
		return 4
	}
	return 6
}

func prefixVersionBits(version int) int {
	if version == 4 {
		return 32
	}
	return 128
}

func defaultMinPrefixLen(version int) int {
	if version == 4 {
		return 8
	}
	return 64
}

func readPoolPrefixes(prefixes []netip.Prefix) ([]netip.Prefix, int, error) {
	if len(prefixes) == 0 {
		return nil, 0, ErrSubnetPoolEmptyPrefixes
	}
	version := prefixIPVersion(prefixes[0])
	for _, prefix := range prefixes[1:] {
		if prefixIPVersion(prefix) != version {
			return nil, 0, ErrSubnetPoolPrefixVersionMismatch
		}
	}
	return compactPrefixes(prefixes), version, nil
}

func validatePoolBounds(version, minimum, maximum, preferred int) error {
	if minimum > maximum {
		return &SubnetPoolBoundsError{"min_prefixlen", minimum, "max_prefixlen", maximum}
	}
	if limit := prefixVersionBits(version); maximum > limit {
		return &SubnetPoolBoundsError{"max_prefixlen", maximum, "ip_version_max", limit}
	}
	if preferred < minimum {
		return &SubnetPoolBoundsError{"default_prefixlen", preferred, "min_prefixlen", minimum}
	}
	if preferred > maximum {
		return &SubnetPoolBoundsError{"default_prefixlen", preferred, "max_prefixlen", maximum}
	}
	return nil
}

func valueOr(value *int, fallback int) int {
	if value != nil {
		return *value
	}
	return fallback
}

func (s *Service) defaultSubnetPoolLocked(caller Caller, version int) (domain.SubnetPool, bool) {
	var found []domain.SubnetPool
	for _, pool := range s.subnetPools {
		if pool.IsDefault && pool.IPVersion == version && (caller.Admin || s.visibleSubnetPool(pool, caller.ProjectID)) {
			found = append(found, pool)
		}
	}
	if len(found) == 0 {
		return domain.SubnetPool{}, false
	}
	slices.SortFunc(found, func(a, b domain.SubnetPool) int { return strings.Compare(a.ID, b.ID) })
	return found[0], true
}

func (s *Service) validateAddressScopeAssociationLocked(caller Caller, pool domain.SubnetPool) error {
	if pool.AddressScopeID == "" {
		return nil
	}
	scope, err := s.callerAddressScope(caller, pool.AddressScopeID)
	if err != nil {
		return err
	}
	if pool.IPVersion != scope.IPVersion {
		return &SubnetPoolAssociationError{
			SubnetPoolID: pool.ID, AddressScopeID: scope.ID, IPVersion: scope.IPVersion,
		}
	}
	if err := s.checkPoolNetworkAffinityLocked(caller, pool); err != nil {
		return err
	}
	for _, other := range s.subnetPools {
		if other.ID != pool.ID && other.AddressScopeID == scope.ID &&
			(caller.Admin || s.visibleSubnetPool(other, caller.ProjectID)) &&
			prefixesOverlap(other.Prefixes, pool.Prefixes) {
			return ErrAddressScopePrefixConflict
		}
	}
	return nil
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1299-L1335
func (s *Service) checkPoolNetworkAffinityLocked(caller Caller, pool domain.SubnetPool) error {
	visible := func(subnet domain.Subnet) bool {
		return caller.Admin || s.subnetInScope(subnet, caller.ProjectID)
	}
	networks := map[string]bool{}
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == pool.ID && visible(subnet) {
			networks[subnet.NetworkID] = true
		}
	}
	for _, subnet := range s.subnets {
		if networks[subnet.NetworkID] && subnet.SubnetPoolID != pool.ID &&
			prefixIPVersion(subnet.CIDR) == pool.IPVersion && visible(subnet) {
			return ErrNetworkAddressScopeAffinity
		}
	}
	return nil
}

func (s *Service) CreateSubnetPool(
	projectID string, caller Caller, request SubnetPoolCreate,
) (domain.SubnetPool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createSubnetPoolLocked(projectID, caller, request)
}

func (s *Service) createSubnetPoolLocked(
	projectID string, caller Caller, request SubnetPoolCreate,
) (domain.SubnetPool, error) {
	if err := s.checkSubnetPoolQuotaLocked(projectID); err != nil {
		return domain.SubnetPool{}, err
	}
	prefixes, version, err := readPoolPrefixes(request.Prefixes)
	if err != nil {
		return domain.SubnetPool{}, err
	}
	minimum := valueOr(request.MinPrefixLen, defaultMinPrefixLen(version))
	maximum := valueOr(request.MaxPrefixLen, prefixVersionBits(version))
	preferred := valueOr(request.DefaultPrefixLen, minimum)
	if err := validatePoolBounds(version, minimum, maximum, preferred); err != nil {
		return domain.SubnetPool{}, err
	}
	if request.IsDefault {
		if _, exists := s.defaultSubnetPoolLocked(caller, version); exists {
			return domain.SubnetPool{}, ErrSubnetPoolDefaultExists
		}
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.SubnetPool{}, err
	}
	pool := domain.SubnetPool{
		ID:               id,
		ProjectID:        projectID,
		Name:             request.Name,
		Description:      request.Description,
		IPVersion:        version,
		Prefixes:         prefixes,
		DefaultPrefixLen: preferred,
		MinPrefixLen:     minimum,
		MaxPrefixLen:     maximum,
		DefaultQuota:     request.DefaultQuota,
		IsDefault:        request.IsDefault,
		AddressScopeID:   request.AddressScopeID,
	}
	if err := s.validateAddressScopeAssociationLocked(caller, pool); err != nil {
		return domain.SubnetPool{}, err
	}
	if err := fitsColumn(request.DefaultQuota); err != nil {
		return domain.SubnetPool{}, err
	}
	if request.Shared {
		err := s.checkPoolScopeAccessLocked(id, pool.AddressScopeID, domain.RBACTargetAllProjects)
		if err != nil {
			return domain.SubnetPool{}, err
		}
		if err := s.shareWithAllLocked(projectID, domain.RBACObjectSubnetPool, id); err != nil {
			return domain.SubnetPool{}, err
		}
	}
	pool.StandardAttributes = s.newStandardAttributes(0)
	s.subnetPools[id] = pool
	return s.subnetPoolView(pool, projectID), nil
}

func (s *Service) GetSubnetPool(projectID, id string) (domain.SubnetPool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pool, ok := s.subnetPools[id]
	if !ok || !s.visibleSubnetPool(pool, projectID) {
		return domain.SubnetPool{}, ErrSubnetPoolNotFound
	}
	return s.subnetPoolView(pool, projectID), nil
}

func (s *Service) ListSubnetPoolsPage(
	projectID string, filter SubnetPoolListFilter, options PageOptions,
) Page[domain.SubnetPool] {
	s.mu.RLock()
	var marker *domain.SubnetPool
	if pool, ok := s.subnetPools[options.Marker]; ok && options.Limit > 0 &&
		(filter.AllProjects || s.visibleSubnetPool(pool, projectID)) {
		view := s.subnetPoolView(pool, projectID)
		marker = &view
	}
	pools := []domain.SubnetPool{}
	for _, pool := range s.subnetPools {
		if (filter.AllProjects || s.visibleSubnetPool(pool, projectID)) && filter.matches(s.subnetPoolView(pool, projectID)) {
			pools = append(pools, s.subnetPoolView(pool, projectID))
		}
	}
	s.mu.RUnlock()

	return paginate(pools, options, marker,
		subnetPoolSortFields,
		func(pool domain.SubnetPool) string { return pool.ID })
}

func (s *Service) UpdateSubnetPool(
	projectID string, caller Caller, id string, changes SubnetPoolUpdate,
	ifMatch ...*RevisionMatch,
) (domain.SubnetPool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	original, ok := s.subnetPools[id]
	if !ok || !s.visibleSubnetPool(original, projectID) {
		return domain.SubnetPool{}, ErrSubnetPoolNotFound
	}
	return s.updateSubnetPoolLocked(caller, original, changes, ifMatch...)
}

func (s *Service) updateSubnetPoolLocked(
	caller Caller, original domain.SubnetPool, changes SubnetPoolUpdate,
	ifMatch ...*RevisionMatch,
) (domain.SubnetPool, error) {
	pool := copySubnetPool(original)
	if changes.Prefixes != nil {
		if !prefixesCover(changes.Prefixes, original.Prefixes) {
			return domain.SubnetPool{}, ErrSubnetPoolPrefixesNotSuperset
		}
		pool.Prefixes = compactPrefixes(changes.Prefixes)
	}
	prefixes, version, err := readPoolPrefixes(pool.Prefixes)
	if err != nil {
		return domain.SubnetPool{}, err
	}
	pool.Prefixes, pool.IPVersion = prefixes, version
	pool.MinPrefixLen = valueOr(changes.MinPrefixLen, pool.MinPrefixLen)
	pool.MaxPrefixLen = valueOr(changes.MaxPrefixLen, pool.MaxPrefixLen)
	pool.DefaultPrefixLen = valueOr(changes.DefaultPrefixLen, pool.DefaultPrefixLen)
	if err := validatePoolBounds(version, pool.MinPrefixLen, pool.MaxPrefixLen, pool.DefaultPrefixLen); err != nil {
		return domain.SubnetPool{}, err
	}
	if changes.IsDefault != nil {
		pool.IsDefault = *changes.IsDefault
	}
	if pool.IsDefault && !original.IsDefault {
		if _, exists := s.defaultSubnetPoolLocked(caller, version); exists {
			return domain.SubnetPool{}, ErrSubnetPoolDefaultExists
		}
	}
	if original.AddressScopeID != "" {
		scope, err := s.callerAddressScope(caller, original.AddressScopeID)
		if err != nil {
			return domain.SubnetPool{}, err
		}
		if !caller.Admin && scope.ProjectID != caller.ProjectID {
			return domain.SubnetPool{}, &SubnetPoolSharedScopeUpdateError{
				SubnetPoolID: original.ID, AddressScopeID: scope.ID,
			}
		}
	}
	if changes.AddressScopeID != nil {
		pool.AddressScopeID = *changes.AddressScopeID
	}
	if err := s.validateAddressScopeAssociationLocked(caller, pool); err != nil {
		return domain.SubnetPool{}, err
	}
	if changes.Name != nil {
		pool.Name = *changes.Name
	}
	if changes.Description != nil {
		pool.Description = *changes.Description
	}
	if err := fitsColumn(changes.DefaultQuota); err != nil {
		return domain.SubnetPool{}, err
	}
	if changes.DefaultQuota != nil {
		quota := *changes.DefaultQuota
		pool.DefaultQuota = &quota
	}
	if err := checkRevision(ifMatch, original.StandardAttributes); err != nil {
		return domain.SubnetPool{}, err
	}
	s.reviseIfChanged(original, pool, &pool.StandardAttributes)
	s.subnetPools[pool.ID] = pool
	return s.subnetPoolView(pool, caller.ProjectID), nil
}

func (s *Service) AddSubnetPoolPrefixes(
	projectID string, caller Caller, id string, prefixes []netip.Prefix,
	ifMatch ...*RevisionMatch,
) ([]netip.Prefix, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	original, ok := s.subnetPools[id]
	if !ok || !s.visibleSubnetPool(original, projectID) {
		return nil, ErrSubnetPoolNotFound
	}
	combined := append(slices.Clone(original.Prefixes), prefixes...)
	pool, err := s.updateSubnetPoolLocked(caller, original, SubnetPoolUpdate{Prefixes: combined}, ifMatch...)
	if err != nil {
		return nil, err
	}
	return pool.Prefixes, nil
}

func (s *Service) RemoveSubnetPoolPrefixes(
	projectID string, caller Caller, id string, prefixes []netip.Prefix, ifMatch ...*RevisionMatch,
) ([]netip.Prefix, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, ok := s.subnetPools[id]
	if !ok || !s.visibleSubnetPool(pool, projectID) {
		return nil, ErrSubnetPoolNotFound
	}
	if !prefixesOverlap(pool.Prefixes, prefixes) {
		return slices.Clone(pool.Prefixes), nil
	}
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == id && (caller.Admin || s.subnetInScope(subnet, caller.ProjectID)) &&
			prefixesOverlap([]netip.Prefix{subnet.CIDR}, prefixes) {
			return nil, ErrSubnetPoolPrefixesInUse
		}
	}
	if err := checkRevision(ifMatch, pool.StandardAttributes); err != nil {
		return nil, err
	}
	original := copySubnetPool(pool)
	pool.Prefixes = subtractPrefixes(pool.Prefixes, prefixes)
	s.reviseIfChanged(original, pool, &pool.StandardAttributes)
	s.subnetPools[id] = pool
	return slices.Clone(pool.Prefixes), nil
}

func (s *Service) DeleteSubnetPool(projectID string, caller Caller, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, ok := s.subnetPools[id]
	if !ok || !s.visibleSubnetPool(pool, projectID) {
		return ErrSubnetPoolNotFound
	}
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == id && (caller.Admin || s.visibleSubnet(subnet, caller.ProjectID)) {
			return ErrSubnetPoolInUse
		}
	}
	if err := checkRevision(ifMatch, pool.StandardAttributes); err != nil {
		return err
	}
	delete(s.subnetPools, id)
	s.deleteRBACPoliciesForObject(domain.RBACObjectSubnetPool, id)
	return nil
}

func (s *Service) networkAddressScopeLocked(networkID string, version int) string {
	network := s.networks[networkID]
	for _, subnetID := range network.SubnetIDs {
		subnet := s.subnets[subnetID]
		if pool, ok := s.subnetPools[subnet.SubnetPoolID]; ok && pool.IPVersion == version && pool.AddressScopeID != "" {
			return pool.AddressScopeID
		}
	}
	return ""
}

func (s *Service) NetworkAddressScopes(networkID string) (ipv4, ipv6 string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.networkAddressScopeLocked(networkID, 4), s.networkAddressScopeLocked(networkID, 6)
}
