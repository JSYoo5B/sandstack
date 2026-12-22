package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const deviceOwnerDHCP = "network:dhcp"

type NoServiceSubnetError struct {
	NetworkID   string
	DeviceOwner string
}

func (e *NoServiceSubnetError) Error() string {
	return "No valid service subnet for the given device owner, network " + e.NetworkID +
		", service type " + e.DeviceOwner + "."
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L170-L196
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L675-L705
func (s *Service) narrowToServiceSubnets(network domain.Network, deviceOwner string) (domain.Network, error) {
	var typed, untyped []string
	for _, id := range network.SubnetIDs {
		subnet := s.subnets[id]
		switch {
		case slices.Contains(subnet.ServiceTypes, deviceOwner):
			typed = append(typed, id)
		case len(subnet.ServiceTypes) == 0:
			untyped = append(untyped, id)
		case subnet.EnableDHCP && deviceOwner == deviceOwnerDHCP:
			typed = append(typed, id)
		}
	}
	eligible := append(typed, untyped...)
	if len(eligible) == 0 && len(network.SubnetIDs) > 0 {
		return domain.Network{}, &NoServiceSubnetError{NetworkID: network.ID, DeviceOwner: deviceOwner}
	}
	network.SubnetIDs = eligible
	return network, nil
}
