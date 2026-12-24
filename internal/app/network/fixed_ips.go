package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrFixedIPRequiresSubnets = errors.New("IP allocation requires subnets for network")
	ErrFixedIPSelector        = errors.New("IP allocation requires subnet_id or ip_address")
)

type FixedIPSubnetError struct {
	NetworkID string
	SubnetID  string
}

func (e *FixedIPSubnetError) Error() string {
	return "Failed to create port on network " + e.NetworkID +
		", because fixed_ips included invalid subnet " + e.SubnetID
}

type FixedIPSubnetNotFoundError struct{ SubnetID string }

func (e *FixedIPSubnetNotFoundError) Error() string {
	return ErrSubnetNotFound.Error() + ": " + e.SubnetID
}

func (e *FixedIPSubnetNotFoundError) Unwrap() error { return ErrSubnetNotFound }

// FixedIPRequest asks for an address. DeleteSubnet applies to port updates and
// takes the port off an automatic subnet.
type FixedIPRequest struct {
	SubnetID     string
	Address      netip.Addr
	DeleteSubnet bool
}

// splitDeletedSubnets returns the entries of a port update that ask for an
// address and the subnets the update takes the port off.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L484-L553
func splitDeletedSubnets(requests []FixedIPRequest) ([]FixedIPRequest, []string, error) {
	var deleted []string
	for _, request := range requests {
		if request.SubnetID == "" && (request.DeleteSubnet || !request.Address.IsValid()) {
			return nil, nil, ErrPortFixedIPUpdateWithoutKeys
		}
		if request.DeleteSubnet {
			deleted = append(deleted, request.SubnetID)
		}
	}
	return slices.DeleteFunc(slices.Clone(requests), func(request FixedIPRequest) bool {
		return slices.Contains(deleted, request.SubnetID)
	}), deleted, nil
}

func (s *Service) fixedIPSubnet(
	network domain.Network, fixedIP FixedIPRequest, deviceOwner string,
) (domain.Subnet, *netip.Addr, error) {
	if len(network.SubnetIDs) == 0 {
		return domain.Subnet{}, nil, ErrFixedIPRequiresSubnets
	}
	var requested *netip.Addr
	if fixedIP.Address.IsValid() {
		requested = &fixedIP.Address
	}
	if fixedIP.SubnetID != "" {
		if !slices.Contains(network.SubnetIDs, fixedIP.SubnetID) {
			if _, ok := s.subnets[fixedIP.SubnetID]; !ok {
				return domain.Subnet{}, nil, &FixedIPSubnetNotFoundError{SubnetID: fixedIP.SubnetID}
			}
			return domain.Subnet{}, nil, &FixedIPSubnetError{
				NetworkID: network.ID, SubnetID: fixedIP.SubnetID,
			}
		}
		subnet := s.subnets[fixedIP.SubnetID]
		if requested != nil && !isUsableAddress(subnet, *requested, deviceOwner) {
			return domain.Subnet{}, nil, &PortInvalidIPForSubnetError{Address: *requested}
		}
		return subnet, requested, nil
	}
	if requested == nil {
		return domain.Subnet{}, nil, ErrFixedIPSelector
	}
	for _, id := range network.SubnetIDs {
		if subnet := s.subnets[id]; isUsableAddress(subnet, *requested, deviceOwner) {
			return subnet, requested, nil
		}
	}
	return domain.Subnet{}, nil, &PortInvalidIPForNetworkError{Address: *requested}
}
