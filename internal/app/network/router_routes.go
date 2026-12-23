package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrInvalidRouterRoutes         = errors.New("invalid router routes")
	ErrRouterInterfaceInUseByRoute = errors.New("static route uses the router interface subnet")
)

func (s *Service) AddRouterRoutes(projectID, routerID string, routes []domain.RouterRoute, ifMatch ...*RevisionMatch) (domain.Router, error) {
	return s.changeRouterRoutes(projectID, routerID, routes, true, ifMatch...)
}

func (s *Service) RemoveRouterRoutes(projectID, routerID string, routes []domain.RouterRoute, ifMatch ...*RevisionMatch) (domain.Router, error) {
	return s.changeRouterRoutes(projectID, routerID, routes, false, ifMatch...)
}

func (s *Service) changeRouterRoutes(
	projectID, routerID string,
	routes []domain.RouterRoute,
	add bool,
	ifMatch ...*RevisionMatch,
) (domain.Router, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	router, ok := s.routers[routerID]
	if !ok || router.ProjectID != projectID {
		return domain.Router{}, ErrRouterNotFound
	}
	if len(routes) == 0 {
		s.scheduleRouterLocked(routerID)
		return cloneRouter(router), nil
	}

	updated := slices.Clone(router.Routes)
	if add {
		seen := make(map[domain.RouterRoute]bool, len(updated))
		for _, route := range updated {
			seen[route] = true
		}
		for _, route := range routes {
			if !seen[route] {
				updated = append(updated, route)
				seen[route] = true
			}
		}
	} else {
		remove := make(map[domain.RouterRoute]bool, len(routes))
		for _, route := range routes {
			if !validRouterRouteSyntax(route) {
				return domain.Router{}, ErrInvalidRouterRoutes
			}
			remove[route] = true
		}
		updated = slices.DeleteFunc(updated, func(route domain.RouterRoute) bool { return remove[route] })
	}
	if err := s.validateRouterRoutes(routerID, updated); err != nil {
		return domain.Router{}, err
	}
	if err := s.checkRouterRouteQuotaLocked(router.ProjectID, len(updated)); err != nil {
		return domain.Router{}, err
	}
	if err := checkRevision(ifMatch, router.StandardAttributes); err != nil {
		return domain.Router{}, err
	}
	if !slices.Equal(router.Routes, updated) {
		s.revise(&router.StandardAttributes)
	}
	router.Routes = updated
	s.routers[routerID] = router
	s.scheduleRouterLocked(routerID)
	return cloneRouter(router), nil
}

// validateRouterRoutes checks a full replacement while the write lock is held.
func (s *Service) validateRouterRoutes(routerID string, routes []domain.RouterRoute) error {
	attached, interfaceIPs := s.routerPortAddresses(func(port domain.Port) bool { return port.DeviceID == routerID })
	return checkRouterRoutes(routes, attached, interfaceIPs)
}

func (s *Service) validateRouterGatewayRoutes(
	routerID string, routes []domain.RouterRoute, gateway *domain.RouterGateway,
) error {
	attached, interfaceIPs := s.routerPortAddresses(func(port domain.Port) bool {
		return recordedRouterInterface(port, routerID)
	})
	if gateway != nil {
		for _, subnetID := range s.networks[gateway.NetworkID].SubnetIDs {
			attached = append(attached, s.subnets[subnetID].CIDR)
		}
	}
	return checkRouterRoutes(routes, attached, interfaceIPs)
}

func (s *Service) routerPortAddresses(member func(domain.Port) bool) ([]netip.Prefix, map[netip.Addr]bool) {
	var attached []netip.Prefix
	addresses := make(map[netip.Addr]bool)
	for _, port := range s.ports {
		if !member(port) {
			continue
		}
		for _, fixedIP := range port.FixedIPs() {
			attached = append(attached, s.subnets[fixedIP.SubnetID].CIDR)
			addresses[fixedIP.Address] = true
		}
	}
	return attached, addresses
}

func checkRouterRoutes(routes []domain.RouterRoute, attached []netip.Prefix, interfaceIPs map[netip.Addr]bool) error {
	seen := make(map[domain.RouterRoute]bool, len(routes))
	for _, route := range routes {
		if !validRouterRouteSyntax(route) || seen[route] {
			return ErrInvalidRouterRoutes
		}
		if !slices.ContainsFunc(attached, func(cidr netip.Prefix) bool { return cidr.Contains(route.NextHop) }) {
			return invalidRouterRoutes(routes, "the nexthop is not connected with router")
		}
		if interfaceIPs[route.NextHop] {
			return invalidRouterRoutes(routes, "the nexthop is used by router")
		}
		seen[route] = true
	}
	return nil
}

func (s *Service) checkRouterRouteQuotaLocked(projectID string, routes int) error {
	limit := s.quotaLocked(projectID).RouterRoute
	if limit != unlimitedQuota && routes > limit {
		return ErrRouterRouteOverQuota
	}
	return nil
}

func validRouterRouteSyntax(route domain.RouterRoute) bool {
	return route.Destination.IsValid() && route.Destination == route.Destination.Masked() &&
		!route.Destination.Addr().IsLoopback() && route.NextHop.IsValid() && route.NextHop.Zone() == ""
}

// routerRoutesUseSubnet runs with the write lock held before removing an interface.
func (s *Service) routerRoutesUseSubnet(routerID, subnetID string) bool {
	cidr := s.subnets[subnetID].CIDR
	return slices.ContainsFunc(s.routers[routerID].Routes, func(route domain.RouterRoute) bool {
		return cidr.Contains(route.NextHop)
	})
}
