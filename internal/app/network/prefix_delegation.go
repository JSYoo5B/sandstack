package network

import (
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// provisionalPDPrefix is the CIDR of a subnet that waits for a delegated prefix.
var provisionalPDPrefix = netip.MustParsePrefix("::/64")

func isDelegatedSubnet(subnet domain.Subnet) bool {
	return subnet.SubnetPoolID == domain.PrefixDelegationPoolID
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L826-L846
func validatePrefixDelegation(version int, options SubnetCreate) error {
	if version != 6 {
		return &SubnetRequestError{Message: "Prefix Delegation can only be used with IPv6 subnets."}
	}
	if !isAutoAddressSubnet(domain.Subnet{IPv6RAMode: options.IPv6RAMode}) {
		return &SubnetRequestError{Message: "IPv6 RA Mode must be SLAAC or Stateless for Prefix Delegation."}
	}
	if !isAutoAddressSubnet(domain.Subnet{IPv6AddressMode: options.IPv6AddressMode}) {
		return &SubnetRequestError{Message: "IPv6 Address Mode must be SLAAC or Stateless for Prefix Delegation."}
	}
	return nil
}

// releaseDelegatedAddresses drops the automatic addresses that a port gives up
// by leaving a prefix delegation subnet out of its new fixed IPs. Neutron keeps
// only the addresses of other automatic subnets.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L472-L482
func (s *Service) releaseDelegatedAddresses(
	automatic map[string]netip.Addr, original []domain.FixedIP, requests []FixedIPRequest,
) {
	for _, fixedIP := range original {
		if !isDelegatedSubnet(s.subnets[fixedIP.SubnetID]) {
			continue
		}
		if !slices.ContainsFunc(requests, func(request FixedIPRequest) bool {
			return request.SubnetID == fixedIP.SubnetID || request.Address == fixedIP.Address
		}) {
			delete(automatic, fixedIP.SubnetID)
		}
	}
}
