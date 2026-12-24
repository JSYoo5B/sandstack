package compute

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/neutron.py#L27-L40
const defaultFloatingPool = "public"

var (
	ErrFloatingIPNotFound   = errors.New("floating IP not found")
	ErrFloatingIPRequest    = errors.New("invalid floating IP request")
	ErrFloatingIPConflict   = errors.New("conflicting floating IP request")
	ErrFloatingIPOverQuota  = errors.New("floating IP over quota")
	ErrFloatingIPUnexpected = errors.New("unexpected floating IP failure")
)

type FloatingIPError struct {
	Kind    error
	Message string
}

func (e *FloatingIPError) Error() string { return e.Message }

func (e *FloatingIPError) Unwrap() error { return e.Kind }

func floatingIPError(kind error, format string, args ...any) error {
	return &FloatingIPError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

type NetworkProxyCaller struct {
	ProjectID string
	Admin     bool
}

type floatingIPNetworks interface {
	VisibleNetworks(projectID string, allProjects bool) []networkdomain.Network
	VisibleFloatingIPs(projectID string, allProjects bool) []networkdomain.FloatingIP
	AllocateFloatingIP(projectID, networkID string) (networkdomain.FloatingIP, error)
	AssignFloatingIP(projectID, floatingIPID, portID string, fixedIP netip.Addr) error
	DeleteFloatingIP(projectID, floatingIPID string, ifMatch ...*appnetwork.RevisionMatch) error
}

type ProxyFloatingIP struct {
	ID         string
	Address    netip.Addr
	FixedIP    netip.Addr
	InstanceID *string
	Pool       string
}

func (s *Servers) Networks(caller NetworkProxyCaller) []networkdomain.Network {
	return s.networks.VisibleNetworks(caller.ProjectID, caller.Admin)
}

func (s *Servers) Network(caller NetworkProxyCaller, id string) (networkdomain.Network, bool) {
	networks := s.Networks(caller)
	index := slices.IndexFunc(networks, func(network networkdomain.Network) bool { return network.ID == id })
	if index < 0 {
		return networkdomain.Network{}, false
	}
	return networks[index], true
}

func (s *Servers) FloatingIPPools(caller NetworkProxyCaller) []string {
	pools := []string{}
	for _, network := range s.Networks(caller) {
		if network.External {
			pools = append(pools, poolName(network))
		}
	}
	return pools
}

func (s *Servers) ListFloatingIPs(caller NetworkProxyCaller) []ProxyFloatingIP {
	floatingIPs := []ProxyFloatingIP{}
	for _, floatingIP := range s.networks.VisibleFloatingIPs(caller.ProjectID, false) {
		floatingIPs = append(floatingIPs, s.describeFloatingIP(floatingIP))
	}
	return floatingIPs
}

func (s *Servers) GetFloatingIP(caller NetworkProxyCaller, id string) (ProxyFloatingIP, error) {
	floatingIP, err := s.floatingIPByID(caller, id)
	if err != nil {
		return ProxyFloatingIP{}, err
	}
	return s.describeFloatingIP(floatingIP), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L3007-L3040
func (s *Servers) CreateFloatingIP(caller NetworkProxyCaller, pool string) (ProxyFloatingIP, error) {
	name := pool
	if name == "" {
		name = defaultFloatingPool
	}
	var matches []string
	for _, network := range s.Networks(caller) {
		if network.External && (uuids.IsLike(name) && network.ID == name || !uuids.IsLike(name) && network.Name == name) {
			matches = append(matches, network.ID)
		}
	}
	switch {
	case len(matches) == 0:
		return ProxyFloatingIP{}, floatingIPError(ErrFloatingIPNotFound, "Floating IP pool not found.")
	case len(matches) > 1:
		return ProxyFloatingIP{}, floatingIPError(ErrFloatingIPUnexpected, "Multiple floating IP pools matches found for name '%s'", name)
	}

	floatingIP, err := s.networks.AllocateFloatingIP(caller.ProjectID, matches[0])
	var failure *networkdomain.FloatingIPFailure
	if !errors.As(err, &failure) {
		if err != nil {
			return ProxyFloatingIP{}, err
		}
		return s.describeFloatingIP(floatingIP), nil
	}
	suffix := ""
	if pool != "" {
		suffix = " in pool " + pool
	}
	switch failure.Kind {
	case networkdomain.FloatingIPOverQuota:
		return ProxyFloatingIP{}, floatingIPError(ErrFloatingIPOverQuota, "IP allocation over quota%s.", suffix)
	case networkdomain.FloatingIPExhausted:
		if pool == "" {
			suffix = " available"
		}
		return ProxyFloatingIP{}, floatingIPError(ErrFloatingIPNotFound, "No more floating IPs%s.", suffix)
	default:
		return ProxyFloatingIP{}, floatingIPError(ErrFloatingIPRequest, "%s", failure.Message)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L188-L217
func (s *Servers) DeleteFloatingIP(caller NetworkProxyCaller, id string) error {
	floatingIP, err := s.floatingIPByID(caller, id)
	if err != nil {
		return err
	}
	if _, _, err := s.floatingIPInstance(caller, floatingIP); err != nil {
		return err
	}
	if err := s.networks.DeleteFloatingIP(floatingIP.ProjectID, floatingIP.ID); err != nil {
		return floatingIPError(ErrFloatingIPNotFound, "Floating IP not found for address %s.", floatingIP.FloatingAddress)
	}
	return nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L233-L308
func (s *Servers) AddFloatingIP(
	caller NetworkProxyCaller, projectID, serverID, address string, fixedAddress *string,
) error {
	ports := s.networks.DevicePorts(projectID, serverID)
	if len(ports) == 0 {
		return floatingIPError(ErrFloatingIPRequest, "Instance network is not ready yet")
	}
	var fixed []netip.Addr
	var portIDs []string
	for _, port := range ports {
		for _, fixedIP := range port.FixedIPs() {
			fixed = append(fixed, fixedIP.Address)
			portIDs = append(portIDs, port.ID)
		}
	}
	if len(fixed) == 0 {
		return floatingIPError(ErrFloatingIPRequest, "No fixed IPs associated to instance")
	}
	var index int
	if fixedAddress != nil {
		index = slices.IndexFunc(fixed, func(ip netip.Addr) bool { return ip.String() == *fixedAddress })
		if index < 0 {
			return floatingIPError(ErrFloatingIPRequest, "Specified fixed address not assigned to instance")
		}
	} else {
		index = slices.IndexFunc(fixed, netip.Addr.Is4)
		if index < 0 {
			return floatingIPError(ErrFloatingIPRequest, "Unable to associate floating IP %s to any fixed IPs "+
				"for instance %s. Instance has no fixed IPv4 addresses to associate.", address, serverID)
		}
	}
	unable := func(cause string) error {
		return floatingIPError(ErrFloatingIPRequest,
			"Unable to associate floating IP %s to fixed IP %s for instance %s. Error: %s",
			address, fixed[index], serverID, cause)
	}
	// Nova looks the port up by the server's availability zone, which an
	// offloaded server has lost, also after a failed unshelve put it in ERROR.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2725-L2741
	if detail, err := s.compute.Get(projectID, serverID); err == nil &&
		!detail.Placed && detail.Server.Status() != domain.StatusBuild {
		return unable("Fixed IP not found for address " + fixed[index].String() + ".")
	}

	matches := s.floatingIPsByAddress(caller, address)
	switch {
	case len(matches) == 0:
		return floatingIPError(ErrFloatingIPNotFound, "floating IP not found")
	case len(matches) > 1:
		return unable("Multiple floating IPs are found for address " + address + ".")
	}
	err := s.networks.AssignFloatingIP(matches[0].ProjectID, matches[0].ID, portIDs[index], fixed[index])
	var failure *networkdomain.FloatingIPFailure
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failure) && failure.Kind == networkdomain.FloatingIPConflict:
		return floatingIPError(ErrFloatingIPRequest, "%s", failure.Message)
	default:
		return unable(err.Error())
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L310-L345
func (s *Servers) RemoveFloatingIP(
	caller NetworkProxyCaller, serverID, address string, authorize func(projectID string) bool,
) error {
	matches := s.floatingIPsByAddress(caller, address)
	switch {
	case len(matches) == 0:
		return floatingIPError(ErrFloatingIPNotFound, "Floating IP not found for address %s.", address)
	case len(matches) > 1:
		return floatingIPError(ErrFloatingIPConflict, "Multiple floating IPs are found for address %s.", address)
	}
	floatingIP := matches[0]
	instanceID, projectID, err := s.floatingIPInstance(caller, floatingIP)
	if err != nil {
		return err
	}
	if !authorize(projectID) {
		return nil
	}
	if instanceID == "" || instanceID != serverID {
		return floatingIPError(ErrFloatingIPConflict,
			"Floating IP %s is not associated with instance %s.", address, serverID)
	}
	return s.networks.AssignFloatingIP(floatingIP.ProjectID, floatingIP.ID, "", netip.Addr{})
}

func (s *Servers) floatingIPInstance(
	caller NetworkProxyCaller, floatingIP networkdomain.FloatingIP,
) (instanceID, projectID string, err error) {
	deviceID := s.floatingIPDevice(floatingIP)
	if deviceID == nil || *deviceID == "" {
		return "", "", nil
	}
	owner, ok := s.compute.Owner(*deviceID)
	if !ok || !caller.Admin && owner.ProjectID != caller.ProjectID {
		return "", "", floatingIPError(ErrFloatingIPNotFound, "Instance %s could not be found.", *deviceID)
	}
	return *deviceID, owner.ProjectID, nil
}

func (s *Servers) floatingIPDevice(floatingIP networkdomain.FloatingIP) *string {
	if floatingIP.PortID == "" {
		return nil
	}
	port, err := s.networks.GetPort(floatingIP.ProjectID, floatingIP.PortID)
	if err != nil {
		return nil
	}
	return &port.DeviceID
}

func (s *Servers) floatingIPByID(caller NetworkProxyCaller, id string) (networkdomain.FloatingIP, error) {
	for _, floatingIP := range s.networks.VisibleFloatingIPs(caller.ProjectID, caller.Admin) {
		if floatingIP.ID == id {
			return floatingIP, nil
		}
	}
	return networkdomain.FloatingIP{}, floatingIPError(ErrFloatingIPNotFound, "Floating IP not found for ID %s", id)
}

func (s *Servers) floatingIPsByAddress(caller NetworkProxyCaller, address string) []networkdomain.FloatingIP {
	var matches []networkdomain.FloatingIP
	for _, floatingIP := range s.networks.VisibleFloatingIPs(caller.ProjectID, caller.Admin) {
		if floatingIP.FloatingAddress.String() == address {
			matches = append(matches, floatingIP)
		}
	}
	return matches
}

func (s *Servers) describeFloatingIP(floatingIP networkdomain.FloatingIP) ProxyFloatingIP {
	described := ProxyFloatingIP{
		ID:         floatingIP.ID,
		Address:    floatingIP.FloatingAddress,
		FixedIP:    floatingIP.FixedIP,
		InstanceID: s.floatingIPDevice(floatingIP),
		Pool:       floatingIP.FloatingNetworkID,
	}
	for _, network := range s.networks.VisibleNetworks(floatingIP.ProjectID, true) {
		if network.ID == floatingIP.FloatingNetworkID {
			described.Pool = poolName(network)
		}
	}
	return described
}

func poolName(network networkdomain.Network) string {
	if network.Name != "" {
		return network.Name
	}
	return network.ID
}
