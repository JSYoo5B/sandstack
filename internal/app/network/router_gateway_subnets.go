package network

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// addSubnetToRouterGatewaysLocked gives every router gateway on the network an
// address from a new subnet of an IP version the gateway does not hold yet. A
// gateway that cannot take one keeps its addresses.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L2196-L2228
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L527-L528
func (s *Service) addSubnetToRouterGatewaysLocked(subnet domain.Subnet) {
	for _, routerID := range slices.Sorted(maps.Keys(s.routers)) {
		router := s.routers[routerID]
		if router.Gateway == nil || router.Gateway.NetworkID != subnet.NetworkID ||
			!s.gatewayTakesSubnetLocked(*router.Gateway, subnet) {
			continue
		}
		var fixedIPs []FixedIPRequest
		for _, fixedIP := range router.Gateway.FixedIPs() {
			fixedIPs = append(fixedIPs, FixedIPRequest{SubnetID: fixedIP.SubnetID, Address: fixedIP.Address})
		}
		fixedIPs = append(fixedIPs, FixedIPRequest{SubnetID: subnet.ID})

		original := cloneRouter(router)
		gateway := *cloneGateway(router.Gateway)
		if _, err := s.updateRouterGatewayAddresses(&gateway, fixedIPs); err != nil {
			continue
		}
		router.Gateway = &gateway
		s.reviseIfChanged(original, router, &router.StandardAttributes)
		s.routers[routerID] = router
		s.scheduleGatewaysLocked(original, router)
	}
}

func (s *Service) gatewayTakesSubnetLocked(gateway domain.RouterGateway, subnet domain.Subnet) bool {
	stateful := slices.DeleteFunc(gateway.FixedIPs(), func(fixedIP domain.FixedIP) bool {
		return isAutoAddressSubnet(s.subnets[fixedIP.SubnetID])
	})
	return len(stateful) == 0 ||
		len(stateful) == 1 && stateful[0].Address.Is4() != subnet.CIDR.Addr().Is4()
}
