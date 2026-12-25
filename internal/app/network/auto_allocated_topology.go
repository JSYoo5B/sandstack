package network

import (
	"errors"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	noDefaultExternalNetwork = "No default router:external network"
	noDefaultSubnetPools     = "No default subnetpools defined"
	noProjectNetwork         = "Unable to provide project private network"
	noExternalConnectivity   = "Unable to provide external connectivity"
)

type AutoAllocationError struct{ Reason string }

func (e *AutoAllocationError) Error() string { return "Deployment error: " + e.Reason + "." }

type DefaultExternalNetworkExistsError struct{ NetworkID string }

func (e *DefaultExternalNetworkExistsError) Error() string {
	return "A default external network already exists: " + e.NetworkID + "."
}

type autoTopology struct{ networkID, routerID string }

func (s *Service) checkDefaultExternalNetworkLocked(networkID string) error {
	if id, ok := s.defaultExternalNetworkLocked(); ok && id != networkID {
		return &DefaultExternalNetworkExistsError{NetworkID: id}
	}
	return nil
}

func (s *Service) defaultExternalNetworkLocked() (string, bool) {
	var found []string
	for id, network := range s.networks {
		if network.External && network.IsDefault {
			found = append(found, id)
		}
	}
	if len(found) == 0 {
		return "", false
	}
	return slices.Min(found), true
}

func (s *Service) defaultSubnetPoolsLocked(caller Caller) []domain.SubnetPool {
	var pools []domain.SubnetPool
	for _, version := range []int{4, 6} {
		if pool, ok := s.defaultSubnetPoolLocked(caller, version); ok {
			pools = append(pools, pool)
		}
	}
	return pools
}

// CheckAutoAllocationRequirements answers the dry run of an auto-allocated topology.
func (s *Service) CheckAutoAllocationRequirements(caller Caller) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.defaultExternalNetworkLocked(); !ok {
		return &AutoAllocationError{Reason: noDefaultExternalNetwork}
	}
	if len(s.defaultSubnetPoolsLocked(caller)) == 0 {
		return &AutoAllocationError{Reason: noDefaultSubnetPools}
	}
	return nil
}

// AutoAllocatedTopology returns the network of the project's topology,
// building the topology when the project has none.
func (s *Service) AutoAllocatedTopology(
	caller Caller, projectID string, ifMatch ...*RevisionMatch,
) (string, error) {
	s.autoTopologyMu.Lock()
	defer s.autoTopologyMu.Unlock()

	return s.autoAllocatedTopology(caller, projectID, ifMatch)
}

func (s *Service) autoAllocatedTopology(
	caller Caller, projectID string, ifMatch []*RevisionMatch,
) (string, error) {
	s.mu.Lock()
	topology, ok := s.autoTopologies[projectID]
	if ok {
		if _, exists := s.networks[topology.networkID]; exists {
			s.mu.Unlock()
			return topology.networkID, nil
		}
		delete(s.autoTopologies, projectID)
	}
	external, ok := s.defaultExternalNetworkLocked()
	_, grouped := s.defaultSecurityGroups[projectID]
	s.mu.Unlock()
	if !ok {
		return "", &AutoAllocationError{Reason: noDefaultExternalNetwork}
	}
	if err := refuseConstrainedBuild(ifMatch, grouped); err != nil {
		return "", err
	}
	return s.buildAutoTopology(caller, projectID, external)
}

// refuseConstrainedBuild fails a build on its first write. Neutron reports an
// unmet requirement when that write creates the network, but passes the refusal
// on when it creates the default security group of the project.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/auto_allocate/db.py#L272-L308
func refuseConstrainedBuild(ifMatch []*RevisionMatch, grouped bool) error {
	if !grouped {
		return refuseRevision(ifMatch)
	}
	if slices.ContainsFunc(ifMatch, func(match *RevisionMatch) bool { return match != nil }) {
		return &AutoAllocationError{Reason: noProjectNetwork}
	}
	return nil
}

func (s *Service) buildAutoTopology(caller Caller, projectID, externalID string) (string, error) {
	networkID, subnetIDs, routerID, err := s.createAutoTopologyResources(caller, projectID, externalID)
	if err != nil {
		return "", err
	}
	for i, subnetID := range subnetIDs {
		if _, err := s.AddRouterInterface(projectID, routerID, subnetID); err != nil {
			cleanupErr := s.cleanupAutoTopology(projectID, networkID, routerID, subnetIDs[:i])
			if errors.Is(err, ErrRouterSubnetOverlap) || errors.Is(err, ErrRouterSubnetNoGateway) ||
				errors.Is(err, ErrRouterSubnetAttached) {
				err = &AutoAllocationError{Reason: noExternalConnectivity}
			}
			return "", errors.Join(err, cleanupErr)
		}
	}
	up := true
	if _, err := s.Update(projectID, networkID, NetworkUpdate{AdminStateUp: &up}); err != nil {
		return "", errors.Join(err, s.cleanupAutoTopology(projectID, networkID, routerID, subnetIDs))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.autoTopologies[projectID] = autoTopology{networkID: networkID, routerID: routerID}
	return networkID, nil
}

func (s *Service) createAutoTopologyResources(
	caller Caller, projectID, externalID string,
) (networkID string, subnetIDs []string, routerID string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unmetered = true
	defer func() { s.unmetered = false }()

	network, err := s.createNetworkLocked(projectID, NetworkCreate{Name: "auto_allocated_network", AdminDown: true})
	if err != nil {
		return "", nil, "", err
	}
	discard := func() {
		for _, subnetID := range s.networks[network.ID].SubnetIDs {
			delete(s.subnets, subnetID)
		}
		delete(s.networks, network.ID)
	}
	pools := s.defaultSubnetPoolsLocked(caller)
	for _, pool := range pools {
		subnet, err := s.createSubnetLocked(projectID, network.ID, SubnetCreate{
			Name:      "auto_allocated_subnet_v" + strconv.Itoa(pool.IPVersion),
			IPVersion: pool.IPVersion, SubnetPoolID: pool.ID, EnableDHCP: true, Caller: caller,
		})
		if err != nil {
			discard()
			if errors.Is(err, ErrSubnetPoolQuotaExceeded) {
				return "", nil, "", err
			}
			return "", nil, "", &AutoAllocationError{Reason: noProjectNetwork}
		}
		subnetIDs = append(subnetIDs, subnet.ID)
	}
	if len(pools) == 0 {
		discard()
		return "", nil, "", &AutoAllocationError{Reason: noProjectNetwork}
	}
	router, err := s.createRouterLocked(projectID, "auto_allocated_router", "", true,
		RouterGatewayUpdate{NetworkID: externalID}, nil, RouterOptions{})
	if err != nil {
		discard()
		return "", nil, "", err
	}
	return network.ID, subnetIDs, router.ID, nil
}

// DeleteAutoAllocatedTopology deletes the project's topology. Neutron reads the
// topology before deleting it, so a project without one gets it built first.
func (s *Service) DeleteAutoAllocatedTopology(projectID string, ifMatch ...*RevisionMatch) error {
	s.autoTopologyMu.Lock()
	defer s.autoTopologyMu.Unlock()

	s.mu.RLock()
	topology, ok := s.autoTopologies[projectID]
	var subnetIDs []string
	if ok {
		subnetIDs = slices.Clone(s.networks[topology.networkID].SubnetIDs)
		if _, exists := s.routers[topology.routerID]; !exists {
			topology.routerID = ""
		}
	}
	s.mu.RUnlock()
	if !ok {
		return nil
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	if err := s.cleanupAutoTopology(projectID, topology.networkID, topology.routerID, subnetIDs); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.autoTopologies, projectID)
	return nil
}

func (s *Service) cleanupAutoTopology(projectID, networkID, routerID string, subnetIDs []string) error {
	if routerID != "" {
		for _, subnetID := range subnetIDs {
			_, err := s.RemoveRouterInterface(projectID, routerID, subnetID)
			if err != nil && !errors.Is(err, ErrRouterInterfaceNotFound) && !errors.Is(err, ErrSubnetNotFound) {
				return err
			}
		}
		if err := s.DeleteRouter(projectID, routerID); err != nil && !errors.Is(err, ErrRouterNotFound) {
			return err
		}
	}
	if err := s.Delete(projectID, networkID); err != nil && !errors.Is(err, ErrNetworkNotFound) {
		return err
	}
	return nil
}
