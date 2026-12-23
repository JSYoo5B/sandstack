package network

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// GatewayError is one of Neutron's external gateway multihoming refusals,
// named by the type it reports.
type GatewayError struct {
	Kind    string
	Message string
}

func (e *GatewayError) Error() string { return e.Message }

func unmatchedGateways(routerID string) error {
	return &GatewayError{Kind: "UnableToMatchGateways", Message: fmt.Sprintf(
		"Unable to match a requested gateway port to existing gateway ports for router %s", routerID)}
}

type ExternalGatewayAction int

const (
	AddExternalGateways ExternalGatewayAction = iota
	UpdateExternalGateways
	RemoveExternalGateways
)

// ChangeExternalGateways applies one gateway list action. As upstream, each
// gateway port changes on its own, so a later refusal keeps earlier changes.
func (s *Service) ChangeExternalGateways(
	projectID, routerID string, action ExternalGatewayAction, gateways []RouterGatewayUpdate,
	ifMatch ...*RevisionMatch,
) (domain.Router, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	router, ok := s.routers[routerID]
	if !ok || router.ProjectID != projectID {
		return domain.Router{}, ErrRouterNotFound
	}
	if err := checkRevision(ifMatch, router.StandardAttributes); err != nil {
		return domain.Router{}, err
	}
	original := cloneRouter(router)
	change := gatewayChange{service: s, router: cloneRouter(router)}
	var err error
	switch action {
	case AddExternalGateways:
		err = change.add(gateways)
	case UpdateExternalGateways:
		err = change.update(gateways)
	case RemoveExternalGateways:
		err = change.remove(gateways)
	}
	router = change.router
	s.reviseIfChanged(original, router, &router.StandardAttributes)
	s.routers[routerID] = router
	s.scheduleRouterLocked(routerID)
	if err != nil {
		return domain.Router{}, err
	}
	return cloneRouter(router), nil
}

type gatewayChange struct {
	service *Service
	router  domain.Router
}

func (c *gatewayChange) gateways() []domain.RouterGateway {
	if c.router.Gateway == nil {
		return slices.Clone(c.router.ExtraGateways)
	}
	return append([]domain.RouterGateway{*c.router.Gateway}, c.router.ExtraGateways...)
}

func (c *gatewayChange) setCompatible(update RouterGatewayUpdate) error {
	if _, err := c.service.applyRouterGateway(&c.router, update); err != nil {
		return err
	}
	c.service.routers[c.router.ID] = c.router
	return nil
}

func (c *gatewayChange) validate(update RouterGatewayUpdate) error {
	if update.NetworkID == "" {
		return nil
	}
	s := c.service
	network, ok := s.networks[update.NetworkID]
	if !ok || !s.visibleNetwork(network, c.router.ProjectID) {
		return &NetworkNotFoundError{ID: update.NetworkID}
	}
	if !network.External {
		return refuseRouter(ErrNetworkNotExternal,
			"Bad router request: Network %s is not an external network.", network.ID)
	}
	if err := s.checkRouterGatewayFixedIPs(network, update.ExternalFixedIPs); err != nil {
		return err
	}
	if len(c.router.Routes) == 0 {
		return nil
	}
	compatible := ""
	if c.router.Gateway != nil {
		compatible = c.router.Gateway.PortID
	}
	attached, addresses := s.routerPortAddresses(func(port domain.Port) bool {
		return port.DeviceID == c.router.ID && port.ID != compatible
	})
	for _, subnetID := range network.SubnetIDs {
		attached = append(attached, s.subnets[subnetID].CIDR)
	}
	return checkRouterRoutes(c.router.Routes, attached, addresses)
}

func (c *gatewayChange) add(gateways []RouterGatewayUpdate) error {
	if len(gateways) == 0 {
		return nil
	}
	if len(c.gateways()) == 0 {
		if err := c.setCompatible(gateways[0]); err != nil {
			return err
		}
		gateways = gateways[1:]
	}
	for _, update := range gateways {
		if err := c.validate(update); err != nil {
			return err
		}
		if c.router.Gateway == nil {
			return &GatewayError{Kind: "UnableToAddExtraGateways", Message: fmt.Sprintf(
				"Unable to add extra gateways to a router %s", c.router.ID)}
		}
		if update.NetworkID == "" {
			continue
		}
		s := c.service
		gateway, err := s.createRouterGatewayPort(c.router.ID, s.networks[update.NetworkID], update.ExternalFixedIPs)
		if err != nil {
			return err
		}
		c.router.ExtraGateways = append(slices.Clone(c.router.ExtraGateways), gateway)
	}
	return nil
}

// match pairs requested gateways with attached ports. A port is matched in full
// only when its address set equals the requested one.
func (c *gatewayChange) match(
	gateways []RouterGatewayUpdate, strict bool,
) (partial map[string]RouterGatewayUpdate, full map[string]bool, unmatched []RouterGatewayUpdate, err error) {
	partial, full = map[string]RouterGatewayUpdate{}, map[string]bool{}
	for _, update := range gateways {
		var candidates []domain.RouterGateway
		for _, gateway := range c.gateways() {
			if gateway.NetworkID == update.NetworkID {
				candidates = append(candidates, gateway)
			}
		}
		if len(candidates) == 0 {
			unmatched = append(unmatched, update)
			continue
		}
		if len(update.ExternalFixedIPs) == 0 {
			if len(candidates) > 1 {
				return nil, nil, nil, unmatchedGateways(c.router.ID)
			}
			partial[candidates[0].PortID] = update
			continue
		}
		wanted := map[netip.Addr]bool{}
		for _, fixedIP := range update.ExternalFixedIPs {
			wanted[fixedIP.Address] = true
		}
		found := false
		for _, gateway := range candidates {
			current := map[netip.Addr]bool{}
			common := 0
			for _, fixedIP := range gateway.FixedIPs() {
				current[fixedIP.Address] = true
				if wanted[fixedIP.Address] {
					common++
				}
			}
			if common == 0 {
				continue
			}
			partial[gateway.PortID] = update
			full[gateway.PortID] = common == len(current) && common == len(wanted)
			found = true
			break
		}
		if !found {
			if strict {
				return nil, nil, nil, unmatchedGateways(c.router.ID)
			}
			unmatched = append(unmatched, update)
		}
	}
	return partial, full, unmatched, nil
}

func (c *gatewayChange) deleteExtra(portID string) error {
	index := slices.IndexFunc(c.router.ExtraGateways, func(g domain.RouterGateway) bool { return g.PortID == portID })
	if index < 0 {
		return nil
	}
	networkID := c.router.ExtraGateways[index].NetworkID
	s := c.service
	attached := 0
	for _, gateway := range c.gateways() {
		if gateway.NetworkID == networkID {
			attached++
		}
	}
	if attached < 2 {
		for _, floatingIP := range s.floatingIPs {
			if floatingIP.RouterID == c.router.ID && floatingIP.FloatingNetworkID == networkID {
				return gatewayInUseByFloatingIP(c.router.ID, networkID)
			}
		}
	}
	s.deletePort(portID)
	c.router.ExtraGateways = slices.Delete(slices.Clone(c.router.ExtraGateways), index, index+1)
	s.routers[c.router.ID] = c.router
	return nil
}

func (c *gatewayChange) remove(gateways []RouterGatewayUpdate) error {
	if len(gateways) == 0 {
		return nil
	}
	if len(c.gateways()) == 0 {
		return &GatewayError{Kind: "UnableToRemoveGateways", Message: fmt.Sprintf(
			"Unable to remove extra gateways from a router %s", c.router.ID)}
	}
	for _, update := range gateways {
		if err := c.validate(update); err != nil {
			return err
		}
	}
	partial, _, unmatched, err := c.match(gateways, true)
	if err != nil {
		return err
	}
	if len(unmatched) > 0 {
		return unmatchedGateways(c.router.ID)
	}
	removeCompatible := false
	if c.router.Gateway != nil {
		_, removeCompatible = partial[c.router.Gateway.PortID]
	}
	for _, gateway := range slices.Clone(c.router.ExtraGateways) {
		if _, found := partial[gateway.PortID]; found {
			if err := c.deleteExtra(gateway.PortID); err != nil {
				return err
			}
		}
	}
	if removeCompatible {
		return c.setCompatible(RouterGatewayUpdate{})
	}
	return nil
}

func (c *gatewayChange) update(gateways []RouterGatewayUpdate) error {
	if len(gateways) == 0 {
		for _, gateway := range slices.Clone(c.router.ExtraGateways) {
			if err := c.deleteExtra(gateway.PortID); err != nil {
				return err
			}
		}
		if c.router.Gateway == nil {
			return nil
		}
		return c.setCompatible(RouterGatewayUpdate{})
	}
	for _, update := range gateways {
		if err := c.validate(update); err != nil {
			return err
		}
	}
	first, _, _, err := c.match(gateways[:1], false)
	if err != nil {
		return err
	}
	for portID := range first {
		c.promote(portID)
	}
	if err := c.setCompatible(gateways[0]); err != nil {
		return err
	}
	partial, full, unmatched, err := c.match(gateways[1:], false)
	if err != nil {
		return err
	}
	for _, gateway := range c.gateways() {
		update, found := partial[gateway.PortID]
		if !found || len(update.ExternalFixedIPs) == 0 {
			continue
		}
		if err := c.readdress(gateway.PortID, update.ExternalFixedIPs); err != nil {
			return err
		}
	}
	for _, gateway := range slices.Clone(c.router.ExtraGateways) {
		if _, found := partial[gateway.PortID]; found || full[gateway.PortID] {
			continue
		}
		if err := c.deleteExtra(gateway.PortID); err != nil {
			return err
		}
	}
	return c.add(unmatched)
}

// promote makes an extra gateway port the compatibility gateway.
func (c *gatewayChange) promote(portID string) {
	index := slices.IndexFunc(c.router.ExtraGateways, func(g domain.RouterGateway) bool { return g.PortID == portID })
	if index < 0 || c.router.Gateway == nil {
		return
	}
	extras := slices.Clone(c.router.ExtraGateways)
	promoted := extras[index]
	promoted.EnableSNAT = c.router.Gateway.EnableSNAT
	extras[index] = *c.router.Gateway
	c.router.Gateway, c.router.ExtraGateways = &promoted, extras
}

func (c *gatewayChange) readdress(portID string, fixedIPs []FixedIPRequest) error {
	if c.router.Gateway != nil && c.router.Gateway.PortID == portID {
		updated := *cloneGateway(c.router.Gateway)
		if _, err := c.service.updateRouterGatewayAddresses(&updated, fixedIPs); err != nil {
			return err
		}
		c.router.Gateway = &updated
		return nil
	}
	index := slices.IndexFunc(c.router.ExtraGateways, func(g domain.RouterGateway) bool { return g.PortID == portID })
	extras := slices.Clone(c.router.ExtraGateways)
	if _, err := c.service.updateRouterGatewayAddresses(&extras[index], fixedIPs); err != nil {
		return err
	}
	c.router.ExtraGateways = extras
	return nil
}

// checkGatewaySubnetConflicts lets gateway ports share their external subnets.
func (s *Service) checkGatewaySubnetConflicts(routerID string, subnets []domain.Subnet) error {
	gateway, internal := map[string]domain.Subnet{}, []domain.Subnet{}
	for _, port := range s.ports {
		for _, subnet := range s.routerPortSubnets(routerID, port) {
			if port.DeviceOwner == domain.DeviceOwnerRouterGateway {
				gateway[subnet.ID] = subnet
			} else {
				internal = append(internal, subnet)
			}
		}
	}
	existing := internal
	for _, subnet := range gateway {
		existing = append(existing, subnet)
	}
	slices.SortFunc(existing, func(a, b domain.Subnet) int { return strings.Compare(a.ID, b.ID) })
	for _, subnet := range subnets {
		if slices.ContainsFunc(internal, func(used domain.Subnet) bool { return used.ID == subnet.ID }) {
			return refuseRouter(ErrRouterSubnetAttached,
				"Bad router request: Router already has a port on subnet %s.", subnet.ID)
		}
	}
	for _, used := range existing {
		for _, subnet := range subnets {
			if _, shared := gateway[subnet.ID]; !shared && subnet.CIDR.Overlaps(used.CIDR) {
				return refuseRouter(ErrRouterSubnetOverlap,
					"Bad router request: Cidr %s of subnet %s overlaps with cidr %s of subnet %s.",
					subnet.CIDR, subnet.ID, used.CIDR, used.ID)
			}
		}
	}
	return nil
}
