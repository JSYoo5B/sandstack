package loadbalancer

import (
	"errors"
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// VIPRequest is where a client asks for the virtual IP to be. An empty field
// was not given.
type VIPRequest struct {
	Address     string
	PortID      string
	SubnetID    string
	NetworkID   string
	QoSPolicyID *string
	// SecurityGroupIDs is nil when the request does not name any.
	SecurityGroupIDs []string
}

const (
	vipPortNamePrefix = "octavia-lb-"
	vipDevicePrefix   = "lb-"
	vipDeviceOwner    = "Octavia"
	// Octavia's single topology needs a VIP and one amphora address.
	vipAddressesNeeded = 2
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/load_balancer.py
func (s *Service) resolveVIP(
	viewer Viewer, request VIPRequest, additional []domain.AdditionalVIP,
) (domain.VIP, error) {
	vip := domain.VIP{
		Address: request.Address, PortID: request.PortID, SubnetID: request.SubnetID,
		NetworkID: request.NetworkID, SecurityGroupIDs: request.SecurityGroupIDs,
	}
	if request.QoSPolicyID != nil {
		vip.QoSPolicyID = *request.QoSPolicyID
	}
	var err error
	switch {
	case vip.PortID != "":
		err = s.resolveVIPPort(viewer, &vip, request.QoSPolicyID == nil)
	case vip.NetworkID != "":
		err = s.resolveVIPNetwork(viewer, &vip)
	case vip.SubnetID != "":
		subnet, found := s.networking.Subnet(viewer, vip.SubnetID)
		if !found {
			return domain.VIP{}, subresourceNotFound("Subnet", vip.SubnetID)
		}
		vip.NetworkID = subnet.NetworkID
	default:
		err = invalid("VIP must contain one of: vip_port_id, vip_network_id, vip_subnet_id.")
	}
	if err != nil {
		return domain.VIP{}, err
	}
	if vip.QoSPolicyID != "" && !s.networking.HasQoSPolicy(viewer, vip.QoSPolicyID) {
		return domain.VIP{}, subresourceNotFound("qos_policy", vip.QoSPolicyID)
	}
	if err := s.checkVIPSubnets(vip.SubnetID, additional); err != nil {
		return domain.VIP{}, err
	}
	return vip, s.checkSecurityGroups(viewer, vip.SecurityGroupIDs)
}

// resolveVIPPort takes the network, subnet, and address from the given port.
// With both an address and a subnet that the port does not hold, Octavia fails
// later in its driver; the emulator refuses the request here.
func (s *Service) resolveVIPPort(viewer Viewer, vip *domain.VIP, inheritQoS bool) error {
	port, found := s.networking.Port(viewer, vip.PortID)
	if !found {
		return subresourceNotFound("Port", vip.PortID)
	}
	if port.DeviceID != "" {
		return invalid("Port %s is already used by device %s ", port.ID, port.DeviceID)
	}
	vip.NetworkID = port.NetworkID
	if inheritQoS {
		vip.QoSPolicyID = port.QoSPolicyID
	}
	switch {
	case vip.SubnetID != "":
		if _, found := s.networking.Subnet(viewer, vip.SubnetID); !found {
			return subresourceNotFound("Subnet", vip.SubnetID)
		}
		for _, fixed := range port.FixedIPs {
			if fixed.SubnetID == vip.SubnetID {
				vip.Address = fixed.Address
				return nil
			}
		}
		return invalid("No VIP address found on the specified VIP port within the specified subnet.")
	case vip.Address != "":
		for _, fixed := range port.FixedIPs {
			if sameAddress(fixed.Address, vip.Address) {
				vip.SubnetID = fixed.SubnetID
				return nil
			}
		}
		return invalid("Specified VIP address not found on the specified VIP port.")
	case len(port.FixedIPs) == 1:
		vip.SubnetID, vip.Address = port.FixedIPs[0].SubnetID, port.FixedIPs[0].Address
		return nil
	default:
		return invalid("VIP port's subnet could not be determined. " +
			"Please specify either a VIP subnet or address.")
	}
}

func (s *Service) resolveVIPNetwork(viewer Viewer, vip *domain.VIP) error {
	network, found := s.networking.Network(viewer, vip.NetworkID)
	if !found {
		return subresourceNotFound("Network", vip.NetworkID)
	}
	if vip.SubnetID != "" {
		for _, subnet := range network.Subnets {
			if subnet.ID == vip.SubnetID {
				return nil
			}
		}
		return subresourceNotFound("Subnet", vip.SubnetID)
	}
	if vip.Address != "" {
		address, err := netip.ParseAddr(vip.Address)
		for _, subnet := range network.Subnets {
			if err == nil && subnet.CIDR.Contains(address) {
				vip.SubnetID = subnet.ID
				return nil
			}
		}
		return invalid("Supplied network does not contain a subnet for VIP address specified.")
	}
	if len(network.Subnets) == 0 {
		return invalid("Supplied network does not contain a subnet.")
	}
	for _, subnet := range network.Subnets {
		if subnet.FreeAddresses < vipAddressesNeeded {
			continue
		}
		if vip.SubnetID == "" {
			vip.SubnetID = subnet.ID
		}
		if subnet.CIDR.Addr().Is4() {
			vip.SubnetID = subnet.ID
			break
		}
	}
	if vip.SubnetID == "" {
		return invalid("Subnet(s) in the supplied network do not contain enough available IPs.")
	}
	return nil
}

// checkVIPSubnets looks the subnets up as Octavia's own service user does.
func (s *Service) checkVIPSubnets(subnetID string, additional []domain.AdditionalVIP) error {
	subnetIDs := []string{subnetID}
	used := map[string]bool{subnetID: true}
	for _, vip := range additional {
		if used[vip.SubnetID] {
			return invalid("Duplicate VIP subnet(s) specified. Only one IP can be bound per subnet.")
		}
		used[vip.SubnetID] = true
		subnetIDs = append(subnetIDs, vip.SubnetID)
	}
	networks := make(map[string]bool)
	for _, id := range subnetIDs {
		subnet, found := s.networking.Subnet(Viewer{Admin: true}, id)
		if !found {
			return invalid("Subnet %s not found", id)
		}
		networks[subnet.NetworkID] = true
	}
	if len(networks) > 1 {
		return invalid("All VIP subnets must belong to the same network.")
	}
	return nil
}

func (s *Service) checkSecurityGroups(viewer Viewer, ids []string) error {
	for _, id := range ids {
		if !s.networking.HasSecurityGroup(viewer, id) {
			return subresourceNotFound("Security Group", id)
		}
	}
	return nil
}

// allocateVIP creates the VIP port, or takes the addresses of the given one.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py
func (s *Service) allocateVIP(balancer *domain.LoadBalancer) error {
	operator := Viewer{Admin: true}
	network, found := s.networking.Network(operator, balancer.VIP.NetworkID)
	if !found {
		return subresourceNotFound("Network", balancer.VIP.NetworkID)
	}
	if network.PortSecurityDisabled {
		return refuse(KindDriver, "Provider '%s' reports error: Port security must be enabled on the VIP network.",
			balancer.Provider)
	}
	var port Port
	if balancer.VIP.PortID != "" {
		port, found = s.networking.Port(operator, balancer.VIP.PortID)
		if !found {
			return subresourceNotFound("Port", balancer.VIP.PortID)
		}
	} else {
		created, err := s.createVIPPort(balancer)
		if err != nil {
			return err
		}
		port = created
	}
	adoptVIPAddresses(balancer, port)
	return nil
}

func (s *Service) createVIPPort(balancer *domain.LoadBalancer) (Port, error) {
	fixedIPs := []FixedIP{{SubnetID: balancer.VIP.SubnetID, Address: balancer.VIP.Address}}
	for _, vip := range balancer.AdditionalVIPs {
		fixedIPs = append(fixedIPs, FixedIP{SubnetID: vip.SubnetID, Address: vip.Address})
	}
	port, err := s.networking.CreateVIPPort(VIPPortRequest{
		ProjectID: balancer.ProjectID, NetworkID: balancer.VIP.NetworkID,
		Name: vipPortNamePrefix + balancer.ID, DeviceID: vipDevicePrefix + balancer.ID,
		DeviceOwner: vipDeviceOwner, QoSPolicyID: balancer.VIP.QoSPolicyID,
		SecurityGroupIDs: balancer.VIP.SecurityGroupIDs, FixedIPs: fixedIPs,
	})
	switch {
	case errors.Is(err, ErrVIPConflict):
		return Port{}, refuse(KindConflict, "The VIP IP address is already in use: %s", err)
	case err != nil:
		return Port{}, refuse(KindDriver, "Provider '%s' reports error: %s", balancer.Provider, err)
	}
	balancer.VIP.PortID, balancer.VIP.OwnsPort = port.ID, true
	return port, nil
}

func adoptVIPAddresses(balancer *domain.LoadBalancer, port Port) {
	for _, fixed := range port.FixedIPs {
		if fixed.SubnetID == balancer.VIP.SubnetID {
			balancer.VIP.Address = fixed.Address
			break
		}
	}
	for i := range balancer.AdditionalVIPs {
		vip := &balancer.AdditionalVIPs[i]
		vip.PortID = port.ID
		for _, fixed := range port.FixedIPs {
			if fixed.SubnetID == vip.SubnetID {
				vip.Address = fixed.Address
			}
		}
	}
}

// settleVIPPort does the part of a load balancer's own work that reaches
// Networking. A creation and a failover rebuild a missing port at the same
// address, and an update fails without its port.
//
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L71-L81
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L380-L394
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L474-L492
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L612-L708
func (s *Service) settleVIPPort(balancer *domain.LoadBalancer, work operation) error {
	if _, found := s.networking.Port(Viewer{Admin: true}, balancer.VIP.PortID); !found {
		if !work.rebuildsPort {
			return subresourceNotFound("Port", balancer.VIP.PortID)
		}
		port, err := s.createVIPPort(balancer)
		if err != nil {
			return err
		}
		adoptVIPAddresses(balancer, port)
		return nil
	}
	if work.portChange == (VIPPortChange{}) {
		return nil
	}
	return s.networking.UpdateVIPPort(balancer.ProjectID, balancer.VIP.PortID, work.portChange)
}

func sameAddress(a, b string) bool {
	first, firstErr := netip.ParseAddr(a)
	second, secondErr := netip.ParseAddr(b)
	return firstErr == nil && secondErr == nil && first == second
}
