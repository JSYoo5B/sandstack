package network

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	ipv4MinimumMTU = 68
	ipv6MinimumMTU = 1280
)

type MTUTooBigError struct {
	Maximum int
}

func (e *MTUTooBigError) Error() string {
	return fmt.Sprintf("Requested MTU is too big, maximum is %d", e.Maximum)
}

type MTUSubnetConflictError struct {
	NetworkID string
	Minimum   int
}

func (e *MTUSubnetConflictError) Error() string {
	return fmt.Sprintf("MTU of %s is not valid, subnet requires a minimum of %d", e.NetworkID, e.Minimum)
}

func checkMaximumMTU(network domain.Network, mtu int) error {
	if maximum := network.MaxMTU(); mtu > 0 && maximum < mtu {
		return &MTUTooBigError{Maximum: maximum}
	}
	return nil
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L848-L866
func checkSubnetMTU(network domain.Network, mtu, ipVersion int) error {
	if mtu < ipv4MinimumMTU {
		return &MTUSubnetConflictError{NetworkID: network.ID, Minimum: ipv4MinimumMTU}
	}
	if ipVersion == 6 && mtu < ipv6MinimumMTU {
		return &MTUSubnetConflictError{NetworkID: network.ID, Minimum: ipv6MinimumMTU}
	}
	return nil
}

func (s *Service) checkNetworkSubnetsMTULocked(network domain.Network, mtu int) error {
	for _, subnetID := range network.SubnetIDs {
		if err := checkSubnetMTU(network, mtu, prefixIPVersion(s.subnets[subnetID].CIDR)); err != nil {
			return err
		}
	}
	return nil
}
