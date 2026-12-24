package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrDeviceIDNotOwnedByProject = errors.New("device is not owned by the port project")

type DeviceIDNotOwnedByProjectError struct{ DeviceID string }

func (e *DeviceIDNotOwnedByProjectError) Error() string { return ErrDeviceIDNotOwnedByProject.Error() }
func (e *DeviceIDNotOwnedByProjectError) Unwrap() error { return ErrDeviceIDNotOwnedByProject }

type ServicePortInUseError struct {
	PortID      string
	DeviceOwner string
}

func (e *ServicePortInUseError) Error() string { return ErrServicePortInUse.Error() }
func (e *ServicePortInUseError) Unwrap() error { return ErrServicePortInUse }

var routerInterfaceOwners = []string{
	domain.DeviceOwnerRouterInterface,
	"network:ha_router_replicated_interface",
	"network:router_interface_distributed",
}

// Ports of these owners do not keep their network or subnet from being deleted.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/_constants.py#L85-L87
var autoDeletePortOwners = []string{
	deviceOwnerDHCP,
	"network:distributed",
	"network:floatingip_agent_gateway",
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/constants.py#L80-L86
func takesNoAutomaticAddress(deviceOwner string) bool {
	return deviceOwner == "network:router_centralized_snat" || slices.Contains(routerInterfaceOwners, deviceOwner)
}

func (s *Service) checkRouterDeviceID(projectID, deviceID, deviceOwner string, admin bool) error {
	if admin || !slices.Contains(routerInterfaceOwners, deviceOwner) {
		return nil
	}
	if router, found := s.routers[deviceID]; found && router.ProjectID != projectID {
		return &DeviceIDNotOwnedByProjectError{DeviceID: deviceID}
	}
	return nil
}

func (s *Service) checkPortDeviceUpdate(port domain.Port, changes PortUpdate) error {
	deviceID, deviceOwner := port.DeviceID, port.DeviceOwner
	if changes.DeviceOwner != nil && *changes.DeviceOwner != "" {
		deviceOwner = *changes.DeviceOwner
	}
	changedID := changes.DeviceID == nil || *changes.DeviceID != port.DeviceID
	if changes.DeviceID != nil && *changes.DeviceID != "" {
		deviceID = *changes.DeviceID
	}
	if changes.DeviceOwner == nil && (deviceOwner == "" || !changedID) {
		return nil
	}
	return s.checkRouterDeviceID(port.ProjectID, deviceID, deviceOwner, changes.Admin)
}

var ErrGatewayPortReferenced = errors.New("port is referenced as a router gateway")

func (s *Service) checkServicePortDeletion(port domain.Port) error {
	var inUse bool
	switch port.DeviceOwner {
	case domain.DeviceOwnerFloatingIP:
		_, inUse = s.floatingIPs[port.DeviceID]
	case domain.DeviceOwnerRouterGateway, domain.DeviceOwnerRouterInterface,
		"network:ha_router_replicated_interface":
		_, inUse = s.routers[port.DeviceID]
	}
	if inUse {
		return &ServicePortInUseError{PortID: port.ID, DeviceOwner: port.DeviceOwner}
	}
	if router, found := s.routers[port.RouterID]; found && router.Gateway != nil && router.Gateway.PortID == port.ID {
		return ErrGatewayPortReferenced
	}
	return nil
}
