package network

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrNetworkNotFound       = errors.New("network not found")
	ErrNetworkIDGeneration   = errors.New("network ID generation failed")
	ErrNetworkInUse          = errors.New("network has attached ports")
	ErrNetworkForeignSubnets = errors.New("network holds subnets of another project")
	ErrNetworkForbidden      = errors.New("network is owned by another project")
)

const networkIDAttempts = 8

var networkIDPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type Service struct {
	mu                      sync.RWMutex
	seed                    domain.Network
	external                domain.Network
	externalSubnet          domain.Subnet
	defaultPools            []domain.SubnetPool
	networks                map[string]domain.Network
	subnets                 map[string]domain.Subnet
	ports                   map[string]domain.Port
	routers                 map[string]domain.Router
	securityGroups          map[string]domain.SecurityGroup
	defaultRules            []domain.SecurityGroupDefaultRule
	securityGroupRuleGroups map[string]string
	defaultSecurityGroups   map[string]string
	floatingIPs             map[string]domain.FloatingIP
	portForwardings         map[string]domain.PortForwarding
	rbacPolicies            map[string]domain.RBACPolicy
	addressScopes           map[string]domain.AddressScope
	addressGroups           map[string]domain.AddressGroup
	trunks                  map[string]domain.Trunk
	subnetPools             map[string]domain.SubnetPool
	qosPolicies             map[string]domain.QoSPolicy
	agents                  []domain.Agent
	flavorState             flavorState
	dhcpBindings            map[string]string
	l3Bindings              map[string]map[string]int
	fipDetailUnavailable    map[string]struct{}
	detailUnavailable       map[string]bool
	unavailableLists        map[string]struct{}
	unavailablePortLists    map[string]struct{}
	unavailableSubnetLists  map[string]struct{}
	portUpdateUnavailable   map[string]struct{}
	staleDetails            map[string]domain.Network
	newID                   func() string
	now                     func() time.Time
	standardAttrIDs         int64
	autoTopologies          map[string]autoTopology
	autoTopologyMu          sync.Mutex
	// unmetered marks resources a service plugin creates past the API quota check.
	unmetered                    bool
	fixtureAttributes            fixtureStandardAttributes
	networkQuotaLimits           map[string]int
	subnetPoolQuotaLimits        map[string]int
	trunkQuotaLimits             map[string]int
	subnetQuotaLimits            map[string]int
	portQuotaLimits              map[string]int
	routerQuotaLimits            map[string]int
	routerRouteQuotaLimits       map[string]int
	floatingIPQuotaLimits        map[string]int
	securityGroupQuotaLimits     map[string]int
	securityGroupRuleQuotaLimits map[string]int
	rbacPolicyQuotaLimits        map[string]int
}

type ListFilter struct {
	IDs             []string
	Names           []string
	Descriptions    []string
	Revisions       RevisionFilter
	ProjectIDs      []string
	TenantIDs       []string
	Shared          *bool
	Statuses        []string
	AdminStates     []bool
	External        []bool
	VLANTransparent []bool
	QinQ            []bool
	MTUs            []string
	Tags            TagFilter
	Provider        ProviderFilter
	AllProjects     bool
}

// New starts a service with one private network and its default security group.
// The generator supplies a lowercase UUID on success or an empty string on failure.
func New(seed domain.Network, newID func() string) *Service {
	return NewWithExternalNetwork(seed, domain.Network{}, domain.Subnet{}, newID)
}

func NewWithExternalNetwork(seed, external domain.Network, subnet domain.Subnet, newID func() string) *Service {
	seed.SubnetIDs = nil
	external.SubnetIDs = nil
	external.External = external.ID != ""
	if external.External && subnet.ID != "" {
		subnet.NetworkID = external.ID
		subnet.ProjectID = external.ProjectID
		subnet.External = true
		external.SubnetIDs = []string{subnet.ID}
	} else {
		subnet = domain.Subnet{}
	}
	s := &Service{
		seed:           seed,
		external:       external,
		externalSubnet: subnet,
		newID:          newID,
	}
	s.restoreFixtures()
	s.captureFixtureAttributes()
	return s
}

func (s *Service) restoreFixtures() {
	s.networkQuotaLimits = make(map[string]int)
	s.subnetPoolQuotaLimits = make(map[string]int)
	s.trunkQuotaLimits = make(map[string]int)
	s.subnetQuotaLimits = make(map[string]int)
	s.portQuotaLimits = make(map[string]int)
	s.routerQuotaLimits = make(map[string]int)
	s.routerRouteQuotaLimits = make(map[string]int)
	s.floatingIPQuotaLimits = make(map[string]int)
	s.securityGroupQuotaLimits = make(map[string]int)
	s.securityGroupRuleQuotaLimits = make(map[string]int)
	s.rbacPolicyQuotaLimits = make(map[string]int)
	s.standardAttrIDs = 0
	seed := snapshot(s.seed)
	seed.StandardAttributes = s.newStandardAttributes(1)
	s.networks = map[string]domain.Network{}
	s.autoTopologies = make(map[string]autoTopology)
	segment, _ := s.allocateTenantSegmentLocked(nil)
	seed.Segments = []domain.Segment{s.recordSegment(segment)}
	s.networks[seed.ID] = seed
	s.subnets = make(map[string]domain.Subnet)
	if s.external.External {
		external := snapshot(s.external)
		external.StandardAttributes = s.newStandardAttributes(1)
		external.Segments = []domain.Segment{s.recordSegment(domain.ExternalSegment())}
		s.networks[external.ID] = external
	}
	if s.externalSubnet.ID != "" {
		subnet := copySubnet(s.externalSubnet)
		subnet.StandardAttributes = s.newStandardAttributes(0)
		s.subnets[subnet.ID] = subnet
		external := s.networks[s.external.ID]
		s.revise(&external.StandardAttributes)
		s.networks[external.ID] = external
	}
	s.ports = make(map[string]domain.Port)
	s.routers = make(map[string]domain.Router)
	s.floatingIPs = make(map[string]domain.FloatingIP)
	s.portForwardings = make(map[string]domain.PortForwarding)
	s.rbacPolicies = make(map[string]domain.RBACPolicy)
	s.restoreExternalPolicy()
	s.addressScopes = make(map[string]domain.AddressScope)
	s.addressGroups = make(map[string]domain.AddressGroup)
	s.trunks = make(map[string]domain.Trunk)
	s.subnetPools = make(map[string]domain.SubnetPool)
	s.restoreDefaultSubnetPools()
	s.qosPolicies = make(map[string]domain.QoSPolicy)
	s.flavorState = flavorState{}
	s.restoreAgents()
	s.fipDetailUnavailable = make(map[string]struct{})
	s.detailUnavailable = make(map[string]bool)
	s.unavailableLists = make(map[string]struct{})
	s.unavailablePortLists = make(map[string]struct{})
	s.unavailableSubnetLists = make(map[string]struct{})
	s.portUpdateUnavailable = make(map[string]struct{})
	s.staleDetails = make(map[string]domain.Network)
	s.resetSecurityGroups()
}

func (s *Service) Get(projectID, networkID string) (domain.Network, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, ok := s.networks[networkID]
	if !ok || !s.visibleNetwork(network, projectID) {
		return domain.Network{}, ErrNetworkNotFound
	}
	return snapshot(network), nil
}

// List returns the project's matching networks ordered by ID.
func (s *Service) List(projectID string, filter ListFilter) []domain.Network {
	page, _ := s.ListNetworksPage(projectID, filter, NetworkPageOptions{})
	return page.Items
}

// ListNetworksPage windows visible matching networks in the requested order.
func (s *Service) ListNetworksPage(
	projectID string, filter ListFilter, options NetworkPageOptions,
) (Page[domain.Network], error) {
	networks := []domain.Network{}
	s.mu.RLock()
	marker, err := s.networkListMarkerLocked(projectID, filter.AllProjects, options.PageOptions)
	if err != nil {
		s.mu.RUnlock()
		return Page[domain.Network]{}, err
	}
	for _, network := range s.networks {
		if !(filter.AllProjects || s.visibleNetwork(network, projectID)) ||
			(filter.Shared != nil && *filter.Shared != s.networkSharedWith(network.ID, projectID)) ||
			(len(filter.IDs) > 0 && !slices.Contains(filter.IDs, network.ID)) ||
			(len(filter.External) > 0 && !slices.Contains(filter.External, network.External)) ||
			(len(filter.VLANTransparent) > 0 && !slices.Contains(filter.VLANTransparent, network.VLANTransparent)) ||
			(len(filter.QinQ) > 0 && !slices.Contains(filter.QinQ, network.QinQ)) ||
			(len(filter.Names) > 0 && !slices.Contains(filter.Names, network.Name)) ||
			(len(filter.Descriptions) > 0 && !slices.Contains(filter.Descriptions, network.Description)) ||
			!filter.Revisions.matches(network.StandardAttributes) ||
			(len(filter.ProjectIDs) > 0 && !slices.Contains(filter.ProjectIDs, network.ProjectID)) ||
			(len(filter.TenantIDs) > 0 && !slices.Contains(filter.TenantIDs, network.ProjectID)) ||
			(len(filter.MTUs) > 0 && !slices.Contains(filter.MTUs, strconv.Itoa(network.MTU()))) ||
			(len(filter.Statuses) > 0 && !slices.Contains(filter.Statuses, network.Status())) ||
			(len(filter.AdminStates) > 0 && !slices.Contains(filter.AdminStates, !network.AdminDown)) ||
			!filter.Tags.matches(network.Tags) || !filter.Provider.matches(network.Segments) {
			continue
		}
		networks = append(networks, snapshot(network))
	}
	s.mu.RUnlock()

	return paginate(networks, options.PageOptions, marker, networkSortFields,
		func(network domain.Network) string { return network.ID }), nil
}

func (s *Service) Create(projectID, name string, adminDown bool) (domain.Network, error) {
	return s.CreateWithPortSecurity(projectID, name, adminDown, true)
}

func (s *Service) CreateWithPortSecurity(
	projectID, name string,
	adminDown, portSecurityEnabled bool,
) (domain.Network, error) {
	return s.CreateNetworkWithHints(projectID, name, adminDown, portSecurityEnabled, nil)
}

func (s *Service) CreateNetworkWithHints(
	projectID, name string,
	adminDown, portSecurityEnabled bool,
	availabilityZoneHints []string,
) (domain.Network, error) {
	return s.CreateNetworkWithRequest(projectID, NetworkCreate{
		Name: name, AdminDown: adminDown, PortSecurityDisabled: !portSecurityEnabled,
		AvailabilityZoneHints: availabilityZoneHints,
	})
}

type NetworkCreate struct {
	Name                  string
	Description           string
	AdminDown             bool
	PortSecurityDisabled  bool
	AvailabilityZoneHints []string
	Shared                bool
	External              bool
	IsDefault             bool
	Provider              ProviderRequest
	MTU                   int
	QoS                   *QoSAttachment
	VLANTransparent       bool
	QinQ                  bool
}

func (s *Service) CreateNetworkWithRequest(projectID string, request NetworkCreate) (domain.Network, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createNetworkLocked(projectID, request)
}

func (s *Service) createNetworkLocked(projectID string, request NetworkCreate) (domain.Network, error) {
	if err := s.checkNetworkQuotaLocked(projectID); err != nil {
		return domain.Network{}, err
	}
	hints, err := s.normalizeAvailabilityZoneHints(
		domain.AvailabilityZoneResourceNetwork, request.AvailabilityZoneHints,
	)
	if err != nil {
		return domain.Network{}, err
	}

	if _, err := s.ensureDefaultSecurityGroup(projectID); err != nil {
		return domain.Network{}, err
	}
	if request.IsDefault {
		if err := s.checkDefaultExternalNetworkLocked(""); err != nil {
			return domain.Network{}, err
		}
	}
	segments, err := s.networkSegmentsLocked(request.Provider)
	if err != nil {
		return domain.Network{}, err
	}
	if err := checkVLANAttributes(request.VLANTransparent, request.QinQ, segments); err != nil {
		return domain.Network{}, err
	}
	if err := checkMaximumMTU(domain.Network{Segments: segments, External: request.External}, request.MTU); err != nil {
		return domain.Network{}, err
	}
	if err := s.checkQoSAttachment("", request.QoS); err != nil {
		return domain.Network{}, err
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.Network{}, err
	}
	network := domain.Network{
		VLANTransparent:       request.VLANTransparent,
		QinQ:                  request.QinQ,
		QoSPolicyID:           cmp.Or(request.QoS.apply(""), s.defaultQoSPolicyID(projectID)),
		Segments:              s.recordSegments(segments),
		External:              request.External,
		IsDefault:             request.IsDefault && request.External,
		ID:                    id,
		Name:                  request.Name,
		Description:           request.Description,
		ProjectID:             projectID,
		AdminDown:             request.AdminDown,
		PortSecurityDisabled:  request.PortSecurityDisabled,
		AvailabilityZoneHints: hints,
		ConfiguredMTU:         request.MTU,
		StandardAttributes:    s.newStandardAttributes(1),
	}
	if err := checkQoSNetworkSupport(s.qosPolicies[network.QoSPolicyID], id); err != nil {
		return domain.Network{}, err
	}
	if request.Shared {
		policyID, err := s.allocateID(nil)
		if err != nil {
			return domain.Network{}, err
		}
		s.rbacPolicies[policyID] = domain.RBACPolicy{
			ID: policyID, ProjectID: projectID, ObjectType: domain.RBACObjectNetwork, ObjectID: id,
			TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessShared,
		}
	}
	if request.External {
		if err := s.addExternalPolicyLocked(projectID, id); err != nil {
			return domain.Network{}, err
		}
	}
	s.networks[id] = network
	return snapshot(network), nil
}

type NetworkUpdate struct {
	Name                *string
	Description         *string
	AdminStateUp        *bool
	PortSecurityEnabled *bool
	External            *bool
	IsDefault           *bool
	Provider            ProviderRequest
	MTU                 *int
	QoS                 *QoSAttachment
	Shared              *bool
	// SubnetScope limits the MTU check to the subnets this project sees; empty covers them all.
	SubnetScope string
}

func (s *Service) Update(projectID, networkID string, changes NetworkUpdate, ifMatch ...*RevisionMatch) (domain.Network, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, err := s.ownedNetwork(projectID, networkID)
	if err != nil {
		return domain.Network{}, err
	}
	original := snapshot(network)
	if changes.Shared != nil && !*changes.Shared {
		if err := s.checkUnshareNetworkLocked(network); err != nil {
			return domain.Network{}, err
		}
	}
	segments, err := s.updateProviderSegmentsLocked(network, changes.Provider)
	if err != nil {
		return domain.Network{}, err
	}
	network.Segments = segments
	if changes.MTU != nil {
		if err := s.checkNetworkSubnetsMTULocked(network, changes.SubnetScope, *changes.MTU); err != nil {
			return domain.Network{}, err
		}
		if err := checkMaximumMTU(network, *changes.MTU); err != nil {
			return domain.Network{}, err
		}
		if mtu := *changes.MTU; mtu != network.MTU() {
			network.ConfiguredMTU = mtu
		}
	}
	if err := s.checkQoSAttachment(network.QoSPolicyID, changes.QoS); err != nil {
		return domain.Network{}, err
	}
	if err := checkRevision(ifMatch, network.StandardAttributes); err != nil {
		return domain.Network{}, err
	}
	setsDefault := changes.IsDefault != nil && (changes.External != nil || original.External)
	if setsDefault && *changes.IsDefault {
		if err := s.checkDefaultExternalNetworkLocked(networkID); err != nil {
			return domain.Network{}, err
		}
	}
	qosPolicyID := changes.QoS.apply(network.QoSPolicyID)
	if err := s.checkQoSNetworkChange(networkID, original.QoSPolicyID, qosPolicyID); err != nil {
		return domain.Network{}, err
	}
	if changes.External != nil {
		if err := s.setExternalLocked(&network, *changes.External, true); err != nil {
			return domain.Network{}, err
		}
	}
	if setsDefault {
		network.IsDefault = *changes.IsDefault && network.External
	}
	if changes.Name != nil {
		network.Name = *changes.Name
	}
	if changes.Description != nil {
		network.Description = *changes.Description
	}
	if changes.AdminStateUp != nil {
		network.AdminDown = !*changes.AdminStateUp
	}
	if changes.PortSecurityEnabled != nil {
		network.PortSecurityDisabled = !*changes.PortSecurityEnabled
	}
	network.QoSPolicyID = qosPolicyID
	sharingChanged, err := s.setNetworkSharedLocked(network, changes.Shared)
	if err != nil {
		return domain.Network{}, err
	}
	if sharingChanged {
		s.revise(&network.StandardAttributes)
	} else {
		s.reviseIfChanged(original, network, &network.StandardAttributes)
	}
	s.networks[networkID] = network
	return snapshot(network), nil
}

func (s *Service) ownedNetwork(projectID, networkID string) (domain.Network, error) {
	network, ok := s.networks[networkID]
	if !ok || !s.visibleNetwork(network, projectID) {
		return domain.Network{}, ErrNetworkNotFound
	}
	if network.ProjectID != projectID {
		return domain.Network{}, ErrNetworkForbidden
	}
	return network, nil
}

// allocateID runs with the write lock held. If supplied, available can reject
// a candidate that conflicts with a resource attribute derived from its ID.
func (s *Service) allocateID(available func(string) bool) (string, error) {
	if s.newID == nil {
		return "", ErrNetworkIDGeneration
	}
	for range networkIDAttempts {
		id := s.newID()
		if !networkIDPattern.MatchString(id) {
			return "", ErrNetworkIDGeneration
		}
		_, networkExists := s.networks[id]
		_, subnetExists := s.subnets[id]
		_, portExists := s.ports[id]
		_, routerExists := s.routers[id]
		_, groupExists := s.securityGroups[id]
		_, ruleExists := s.securityGroupRuleGroups[id]
		_, floatingIPExists := s.floatingIPs[id]
		_, rbacPolicyExists := s.rbacPolicies[id]
		_, addressScopeExists := s.addressScopes[id]
		_, subnetPoolExists := s.subnetPools[id]
		if networkExists || subnetExists || portExists || routerExists || id == s.seed.ID ||
			id == s.external.ID || id == s.externalSubnet.ID ||
			groupExists || ruleExists || floatingIPExists || rbacPolicyExists || addressScopeExists || subnetPoolExists ||
			isDefaultSecurityGroupID(id) ||
			(available != nil && !available(id)) {
			continue
		}
		return id, nil
	}
	return "", ErrNetworkIDGeneration
}

func (s *Service) Delete(projectID, networkID string, ifMatch ...*RevisionMatch) error {
	return s.DeleteAs(Caller{ProjectID: projectID}, projectID, networkID, ifMatch...)
}

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/db_base_plugin_v2.py#L598-L645
func (s *Service) DeleteAs(caller Caller, projectID, networkID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, err := s.ownedNetwork(projectID, networkID)
	if err != nil {
		return err
	}
	if err := s.deleteIdleFloatingIPsLocked(caller, projectID, networkID); err != nil {
		return err
	}
	var inUse, autoDeleted []string
	for _, port := range s.ports {
		switch {
		case port.NetworkID != networkID:
		case slices.Contains(autoDeletePortOwners, port.DeviceOwner):
			autoDeleted = append(autoDeleted, port.ID)
		default:
			inUse = append(inUse, port.ID)
		}
	}
	if len(inUse) > 0 {
		slices.Sort(inUse)
		return &NetworkInUseError{NetworkID: networkID, PortIDs: inUse}
	}
	for _, portID := range autoDeleted {
		if err := s.trunkPortDeletion(portID); err != nil {
			return err
		}
	}
	if err := checkRevision(ifMatch, network.StandardAttributes); err != nil {
		return err
	}
	for _, portID := range autoDeleted {
		s.disassociatePortFloatingIPs(portID)
		s.deletePort(portID)
	}
	scope := projectID
	if caller.Admin {
		scope = ""
	}
	removed := s.scopedSubnetsLocked(network, scope).SubnetIDs
	if len(removed) < len(network.SubnetIDs) {
		stored := s.networks[networkID]
		stored.SubnetIDs = slices.DeleteFunc(slices.Clone(stored.SubnetIDs), func(id string) bool {
			return slices.Contains(removed, id)
		})
		for _, subnetID := range removed {
			delete(s.subnets, subnetID)
			s.revise(&stored.StandardAttributes)
		}
		s.networks[networkID] = stored
		return ErrNetworkForeignSubnets
	}
	for _, subnetID := range removed {
		delete(s.subnets, subnetID)
	}
	delete(s.networks, networkID)
	delete(s.dhcpBindings, networkID)
	s.deleteNetworkRBACPolicies(networkID)
	delete(s.detailUnavailable, networkID)
	delete(s.staleDetails, networkID)
	return nil
}

func (s *Service) SetDown(networkID string, down bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, ok := s.networks[networkID]
	if !ok {
		return ErrNetworkNotFound
	}
	network.Down = down
	s.networks[networkID] = network
	return nil
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.restoreFixtures()
	s.restoreFixtureAttributes()
}

func snapshot(network domain.Network) domain.Network {
	network.SubnetIDs = append([]string(nil), network.SubnetIDs...)
	network.Tags = slices.Clone(network.Tags)
	network.AvailabilityZoneHints = slices.Clone(network.AvailabilityZoneHints)
	network.Segments = slices.Clone(network.Segments)
	return network
}
