package network

import domain "github.com/JSYoo5B/sandstack/internal/domain/network"

type ExternalNetworkInUseError struct{ NetworkID string }

func (e *ExternalNetworkInUseError) Error() string {
	return "external network " + e.NetworkID + " has gateway ports"
}

func (s *Service) setExternalLocked(network *domain.Network, external bool) error {
	if network.External == external {
		return nil
	}
	if !external {
		for _, port := range s.ports {
			if port.NetworkID == network.ID && port.DeviceOwner == domain.DeviceOwnerRouterGateway {
				return &ExternalNetworkInUseError{NetworkID: network.ID}
			}
		}
	}
	network.External = external
	for _, subnetID := range network.SubnetIDs {
		subnet := s.subnets[subnetID]
		subnet.External = external
		s.subnets[subnetID] = subnet
	}
	return nil
}
