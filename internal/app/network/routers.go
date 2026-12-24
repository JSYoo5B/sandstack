package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrRouterNotFound = errors.New("router not found")
	ErrRouterInUse    = errors.New("router has attached interfaces")
)

func (s *Service) CreateRouter(projectID, name, description string, adminStateUp bool) (domain.Router, error) {
	return s.CreateRouterWithGateway(projectID, name, description, adminStateUp, RouterGatewayUpdate{})
}

func (s *Service) CreateRouterWithGateway(
	projectID, name, description string,
	adminStateUp bool,
	gateway RouterGatewayUpdate,
) (domain.Router, error) {
	return s.CreateRouterWithHints(projectID, name, description, adminStateUp, gateway, nil)
}

func (s *Service) CreateRouterWithHints(
	projectID, name, description string,
	adminStateUp bool,
	gateway RouterGatewayUpdate,
	availabilityZoneHints []string,
) (domain.Router, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createRouterLocked(projectID, name, description, adminStateUp, gateway, availabilityZoneHints, RouterOptions{})
}

type RouterOptions struct {
	FlavorID         *string
	DefaultRouteBFD  *bool
	DefaultRouteECMP *bool
	HA               *bool
}

func (s *Service) CreateRouterWithOptions(
	projectID, name, description string,
	adminStateUp bool,
	gateway RouterGatewayUpdate,
	availabilityZoneHints []string,
	options RouterOptions,
) (domain.Router, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createRouterLocked(projectID, name, description, adminStateUp, gateway, availabilityZoneHints, options)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_hamode_db.py#L97-L156
func (s *Service) freeHAVRIDLocked(projectID string) int {
	used := map[int]bool{}
	for _, router := range s.routers {
		if router.ProjectID == projectID {
			used[router.HAVRID] = true
		}
	}
	id := 1
	for used[id] {
		id++
	}
	return id
}

func (s *Service) createRouterLocked(
	projectID, name, description string,
	adminStateUp bool,
	gateway RouterGatewayUpdate,
	availabilityZoneHints []string,
	options RouterOptions,
) (domain.Router, error) {
	if err := s.checkRouterQuotaLocked(projectID); err != nil {
		return domain.Router{}, err
	}
	hints, err := s.normalizeAvailabilityZoneHints(domain.AvailabilityZoneResourceRouter, availabilityZoneHints)
	if err != nil {
		return domain.Router{}, err
	}
	if err := checkRouterHA(domain.Router{}, options.HA); err != nil {
		return domain.Router{}, err
	}
	if options.FlavorID != nil {
		if err := s.checkRouterFlavorLocked(*options.FlavorID); err != nil {
			return domain.Router{}, err
		}
	}

	id, err := s.allocateID(nil)
	if err != nil {
		return domain.Router{}, err
	}
	router := domain.Router{
		ID:                    id,
		HAVRID:                s.freeHAVRIDLocked(projectID),
		ProjectID:             projectID,
		Name:                  name,
		Description:           description,
		AdminStateUp:          adminStateUp,
		AvailabilityZoneHints: hints,
		StandardAttributes:    s.newStandardAttributes(1),
		FlavorID:              options.FlavorID,
		DefaultRouteBFD:       options.DefaultRouteBFD != nil && *options.DefaultRouteBFD,
		DefaultRouteECMP:      options.DefaultRouteECMP != nil && *options.DefaultRouteECMP,
	}
	s.routers[id] = router
	if gateway.NetworkID != "" {
		if _, err := s.applyRouterGateway(&router, gateway); err != nil {
			delete(s.routers, id)
			return domain.Router{}, err
		}
		s.revise(&router.StandardAttributes)
	}
	s.routers[id] = router
	if gateway.NetworkID != "" {
		s.scheduleRouterLocked(id)
	}
	return cloneRouter(router), nil
}

func (s *Service) GetRouter(projectID, routerID string) (domain.Router, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	router, ok := s.routers[routerID]
	if !ok || router.ProjectID != projectID {
		return domain.Router{}, ErrRouterNotFound
	}
	return cloneRouter(router), nil
}

type RouterUpdate struct {
	Name         *string
	Description  *string
	AdminStateUp *bool
	// Routes replaces the entire route list when non-nil.
	Routes           []domain.RouterRoute
	Gateway          *RouterGatewayUpdate
	DefaultRouteBFD  *bool
	DefaultRouteECMP *bool
	// AvailabilityZoneHints replaces the hints when non-nil.
	AvailabilityZoneHints *[]string
	HA                    *bool
}

func (s *Service) UpdateRouter(projectID, routerID string, changes RouterUpdate, ifMatch ...*RevisionMatch) (domain.Router, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	router, ok := s.routers[routerID]
	if !ok || router.ProjectID != projectID {
		return domain.Router{}, ErrRouterNotFound
	}
	original := cloneRouter(router)
	routes := router.Routes
	if err := checkRouterHA(router, changes.HA); err != nil {
		return domain.Router{}, err
	}
	if changes.Routes != nil {
		routes = slices.Clone(changes.Routes)
		if len(routes) == 0 {
			routes = nil
		}
		if err := s.validateRouterRoutes(routerID, routes); err != nil {
			return domain.Router{}, err
		}
		if err := s.checkRouterRouteQuotaLocked(router.ProjectID, len(routes)); err != nil {
			return domain.Router{}, err
		}
	}
	if hints := changes.AvailabilityZoneHints; hints != nil &&
		!slices.Equal(slices.Compact(slices.Sorted(slices.Values(*hints))), router.AvailabilityZoneHints) {
		normalized, err := s.normalizeAvailabilityZoneHints(domain.AvailabilityZoneResourceRouter, *hints)
		if err != nil {
			return domain.Router{}, err
		}
		router.AvailabilityZoneHints = normalized
	}
	undo := func() {}
	if changes.Gateway != nil {
		var err error
		if undo, err = s.applyRouterGateway(&router, *changes.Gateway); err != nil {
			return domain.Router{}, err
		}
		if err := s.validateRouterGatewayRoutes(routerID, routes, router.Gateway); err != nil {
			undo()
			return domain.Router{}, err
		}
	}
	if err := checkRevision(ifMatch, original.StandardAttributes); err != nil {
		undo()
		return domain.Router{}, err
	}
	router.Routes = routes
	if changes.Name != nil {
		router.Name = *changes.Name
	}
	if changes.Description != nil {
		router.Description = *changes.Description
	}
	if changes.AdminStateUp != nil {
		router.AdminStateUp = *changes.AdminStateUp
	}
	if changes.DefaultRouteBFD != nil {
		router.DefaultRouteBFD = *changes.DefaultRouteBFD
	}
	if changes.DefaultRouteECMP != nil {
		router.DefaultRouteECMP = *changes.DefaultRouteECMP
	}
	s.reviseIfChanged(original, router, &router.StandardAttributes)
	if original.Gateway != nil && router.Gateway == nil {
		s.revise(&router.StandardAttributes)
	}
	s.routers[routerID] = router
	s.scheduleRouterLocked(routerID)
	return cloneRouter(router), nil
}

func routerSNAT(router domain.Router) bool {
	return router.Gateway == nil || router.Gateway.EnableSNAT
}

type RouterListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	Revisions    RevisionFilter
	ProjectIDs   []string
	TenantIDs    []string
	AdminStates  []bool
	SNATStates   []bool
	Tags         TagFilter
	AllProjects  bool
}

func (f RouterListFilter) matches(router domain.Router) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, router.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, router.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, router.Description)) &&
		f.Revisions.matches(router.StandardAttributes) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, router.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, router.ProjectID)) &&
		(len(f.AdminStates) == 0 || slices.Contains(f.AdminStates, router.AdminStateUp)) &&
		(len(f.SNATStates) == 0 || slices.Contains(f.SNATStates, routerSNAT(router))) &&
		f.Tags.matches(router.Tags)
}

// ListRouters returns the project's matching routers ordered by ID.
func (s *Service) ListRouters(projectID string, filter RouterListFilter) []domain.Router {
	page, _ := s.ListRoutersPage(projectID, filter, RouterPageOptions{})
	return page.Items
}

func (s *Service) ListRoutersPage(
	projectID string,
	filter RouterListFilter,
	options RouterPageOptions,
) (Page[domain.Router], error) {
	routers := []domain.Router{}
	var marker *domain.Router
	s.mu.RLock()
	if options.Limit > 0 && options.Marker != "" {
		router, exists := s.routers[options.Marker]
		if !exists || !(filter.AllProjects || router.ProjectID == projectID) {
			s.mu.RUnlock()
			return Page[domain.Router]{}, ErrRouterNotFound
		}
		marker = &router
	}
	for _, router := range s.routers {
		if (filter.AllProjects || router.ProjectID == projectID) && filter.matches(router) {
			routers = append(routers, cloneRouter(router))
		}
	}
	s.mu.RUnlock()
	return paginate(routers, options.PageOptions, marker, routerSortFields,
		func(router domain.Router) string { return router.ID },
	), nil
}

func cloneRouter(router domain.Router) domain.Router {
	router.Routes = slices.Clone(router.Routes)
	router.Gateway = cloneGateway(router.Gateway)
	router.ExtraGateways = slices.Clone(router.ExtraGateways)
	for i := range router.ExtraGateways {
		router.ExtraGateways[i].ExtraFixedIPs = slices.Clone(router.ExtraGateways[i].ExtraFixedIPs)
	}
	if router.FlavorID != nil {
		flavorID := *router.FlavorID
		router.FlavorID = &flavorID
	}
	router.Tags = slices.Clone(router.Tags)
	router.AvailabilityZoneHints = slices.Clone(router.AvailabilityZoneHints)
	return router
}

func (s *Service) DeleteRouter(projectID, routerID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	router, ok := s.routers[routerID]
	if !ok || router.ProjectID != projectID {
		return ErrRouterNotFound
	}
	var attached []string
	for _, port := range s.ports {
		if recordedRouterInterface(port, routerID) {
			attached = append(attached, port.ID)
		}
	}
	if len(attached) > 0 {
		return routerInUse(routerID, attached)
	}
	if router.Gateway != nil {
		if s.routerGatewayServesFloatingIPs(routerID) {
			return gatewayInUseByFloatingIP(routerID, router.Gateway.NetworkID)
		}
	}
	if err := checkRevision(ifMatch, router.StandardAttributes); err != nil {
		return err
	}
	if router.Gateway != nil {
		s.deletePort(router.Gateway.PortID)
	}
	for _, gateway := range router.ExtraGateways {
		s.deletePort(gateway.PortID)
	}
	delete(s.routers, routerID)
	delete(s.l3Bindings, routerID)
	return nil
}
