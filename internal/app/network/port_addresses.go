package network

import (
	"crypto/sha256"
	"net"
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (s *Service) selectPortSubnet(
	network domain.Network, requested *string, address *netip.Addr,
) (domain.Subnet, error) {
	if address == nil {
		return s.portSubnet(network, requested)
	}
	return s.portFixedIPSubnet(network, requested, *address)
}

func (s *Service) portSubnet(network domain.Network, requested *string) (domain.Subnet, error) {
	if requested == nil || *requested == "" {
		return domain.Subnet{}, nil
	}
	subnet, ok := s.subnets[*requested]
	if !ok || subnet.NetworkID != network.ID || subnet.ProjectID != network.ProjectID {
		return domain.Subnet{}, ErrPortInvalidSubnet
	}
	return subnet, nil
}

func (s *Service) portFixedIPSubnet(
	network domain.Network, requested *string, address netip.Addr,
) (domain.Subnet, error) {
	if requested != nil {
		subnet, err := s.portSubnet(network, requested)
		if err != nil || subnet.ID == "" {
			return domain.Subnet{}, ErrPortInvalidSubnet
		}
		if !isUsableAddress(subnet, address, "") {
			return domain.Subnet{}, &PortInvalidIPForSubnetError{Address: address}
		}
		return subnet, nil
	}
	for _, id := range network.SubnetIDs {
		subnet := s.subnets[id]
		if isUsableAddress(subnet, address, "") {
			return subnet, nil
		}
	}
	return domain.Subnet{}, &PortInvalidIPForNetworkError{Address: address}
}

func isUsableIPv4(subnet domain.Subnet, address netip.Addr) bool {
	return address.Is4() && isUsableAddress(subnet, address, "")
}

func isUsableAddress(subnet domain.Subnet, address netip.Addr, deviceOwner string) bool {
	if address.Is4() != subnet.CIDR.Addr().Is4() || !subnet.CIDR.Contains(address) {
		return false
	}
	if !address.Is4() {
		return deviceOwner == "" || deviceOwner == domain.DeviceOwnerRouterInterface ||
			deviceOwner == domain.DeviceOwnerRouterGateway || address != subnet.CIDR.Addr()
	}
	return address != subnet.CIDR.Addr() && (subnet.CIDR.Bits() >= 31 || address != lastAddress(subnet.CIDR))
}

func selectPortAddress(subnet domain.Subnet, requested *netip.Addr, used map[netip.Addr]bool) (netip.Addr, error) {
	if requested != nil {
		if used[*requested] {
			return netip.Addr{}, &PortIPAllocatedError{Address: *requested, SubnetID: subnet.ID}
		}
		return *requested, nil
	}
	if subnet.ID == "" {
		return netip.Addr{}, nil
	}
	// Each unsuccessful iteration visits an already allocated address.
	for _, pool := range subnet.AllocationPools {
		for address := pool.Start; address.IsValid() && address.Compare(pool.End) <= 0; address = address.Next() {
			if !used[address] {
				return address, nil
			}
		}
	}
	return netip.Addr{}, &PortIPExhaustedError{NetworkID: subnet.NetworkID}
}

func portMAC(id string) string {
	digest := sha256.Sum256([]byte(id))
	return net.HardwareAddr{0x02, digest[0], digest[1], digest[2], digest[3], digest[4]}.String()
}
