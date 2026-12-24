package network

import (
	"errors"
	"net"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var errInvalidEUI64MAC = errors.New("port MAC address cannot form an EUI-64 address")

// AutoAddressSubnetError rejects a chosen address on a SLAAC or DHCPv6-stateless subnet.
type AutoAddressSubnetError struct {
	Address  netip.Addr
	SubnetID string
}

func (e *AutoAddressSubnetError) Error() string {
	return "IPv6 address " + e.Address.String() + " cannot be directly assigned to a port on subnet " +
		e.SubnetID + " as the subnet is configured for automatic addresses"
}

func isAutoAddressSubnet(subnet domain.Subnet) bool {
	auto := func(mode string) bool {
		return mode == domain.IPv6ModeSLAAC || mode == domain.IPv6ModeDHCPv6Stateless
	}
	return auto(subnet.IPv6AddressMode) || auto(subnet.IPv6RAMode)
}

func eui64Address(prefix netip.Prefix, macAddress string) (netip.Addr, error) {
	mac, err := net.ParseMAC(macAddress)
	if err != nil || len(mac) != 6 {
		return netip.Addr{}, errInvalidEUI64MAC
	}
	address := prefix.Masked().Addr().As16()
	identifier := []byte{mac[0] ^ 0x02, mac[1], mac[2], 0xff, 0xfe, mac[3], mac[4], mac[5]}
	for i, value := range identifier {
		address[8+i] |= value
	}
	return netip.AddrFrom16(address), nil
}

// automaticAddresses returns the port's EUI-64 addresses keyed by subnet ID.
// Router interfaces and their SNAT ports take none.
func (s *Service) automaticAddresses(
	scope string, port domain.Port, requests ...FixedIPRequest,
) (map[string]netip.Addr, error) {
	addresses := map[string]netip.Addr{}
	if takesNoAutomaticAddress(port.DeviceOwner) {
		return addresses, nil
	}
	network, err := s.portSubnetsLocked(port, requests...)
	if err != nil {
		return addresses, nil
	}
	for _, subnetID := range s.scopedSubnetsLocked(network, scope).SubnetIDs {
		subnet := s.subnets[subnetID]
		if !isAutoAddressSubnet(subnet) {
			continue
		}
		address, err := eui64Address(subnet.CIDR, port.MACAddress)
		if err != nil {
			return nil, err
		}
		addresses[subnetID] = address
	}
	return addresses, nil
}

// checkAutomaticAddresses rejects chosen addresses that are not the port's EUI-64 address.
func checkAutomaticAddresses(fixedIPs []domain.FixedIP, automatic map[string]netip.Addr) error {
	for _, fixedIP := range fixedIPs {
		if address, ok := automatic[fixedIP.SubnetID]; ok && address != fixedIP.Address {
			return &AutoAddressSubnetError{Address: fixedIP.Address, SubnetID: fixedIP.SubnetID}
		}
	}
	return nil
}

// setAutomaticAddresses replaces the port's addresses on automatic subnets.
func (s *Service) setAutomaticAddresses(port *domain.Port, automatic map[string]netip.Addr) {
	fixedIPs := slices.DeleteFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
		_, ok := automatic[fixedIP.SubnetID]
		return ok
	})
	for _, subnetID := range s.networks[port.NetworkID].SubnetIDs {
		if address, ok := automatic[subnetID]; ok {
			fixedIPs = append(fixedIPs, domain.FixedIP{SubnetID: subnetID, Address: address})
		}
	}
	port.SetFixedIPs(fixedIPs)
}

// addSubnetAutoAddressesLocked gives a new automatic subnet's address to the network's ports.
func (s *Service) addSubnetAutoAddressesLocked(subnet domain.Subnet) {
	for id, port := range s.ports {
		if port.NetworkID != subnet.NetworkID || takesNoAutomaticAddress(port.DeviceOwner) {
			continue
		}
		network, err := s.portSubnetsLocked(port)
		if err != nil || !slices.Contains(network.SubnetIDs, subnet.ID) {
			continue
		}
		address, err := eui64Address(subnet.CIDR, port.MACAddress)
		if err != nil {
			continue
		}
		port.SetFixedIPs(append(port.FixedIPs(), domain.FixedIP{SubnetID: subnet.ID, Address: address}))
		s.revise(&port.StandardAttributes)
		s.ports[id] = port
		if port.DeviceOwner == domain.DeviceOwnerRouterGateway {
			s.followRouterGatewayPort(port)
		}
	}
}

// removeSubnetAddressesLocked releases the addresses that ports hold on a deleted subnet.
func (s *Service) removeSubnetAddressesLocked(subnetID string) {
	for id, port := range s.ports {
		if !port.UsesSubnet(subnetID) {
			continue
		}
		port.SetFixedIPs(slices.DeleteFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return fixedIP.SubnetID == subnetID
		}))
		s.revise(&port.StandardAttributes)
		s.ports[id] = port
		if port.DeviceOwner == domain.DeviceOwnerRouterGateway {
			s.followRouterGatewayPort(port)
		}
	}
}
