package network

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const ipv4MinimumMTU = 68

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

func checkSubnetMTU(network domain.Network, mtu int) error {
	if mtu < ipv4MinimumMTU && len(network.SubnetIDs) > 0 {
		return &MTUSubnetConflictError{NetworkID: network.ID, Minimum: ipv4MinimumMTU}
	}
	return nil
}
