package compute

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrInvalidInterfaceRequest = errors.New("the interface attachment request is invalid")
	ErrInterfaceNotAttached    = errors.New("the port is not attached to the server")
	ErrExternalNetworkAttach   = errors.New("attaching to an external network is forbidden")
	ErrPortBindingFailed       = errors.New("port binding failed")
	ErrInterfaceNetworkUnknown = errors.New("the requested network does not exist")
	ErrInterfaceFixedIPInvalid = errors.New("the requested address is not usable on the network")
	ErrInterfaceAttachFailed   = errors.New("the host could not attach the interface")
)

type InterfaceError struct {
	Kind    error
	Message string

	exception string
}

func (e *InterfaceError) Error() string { return e.Message }

func (e *InterfaceError) Unwrap() error { return e.Kind }

func interfaceError(kind error, format string, args ...any) error {
	return &InterfaceError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L581-L591
func (s *Servers) externalAttachForbidden(request ActionRequest, network networkdomain.Network) bool {
	if !network.External || s.networks.NetworkShared(request.ProjectID, network.ID) {
		return false
	}
	return !request.Admin || network.ProjectID != request.ProjectID
}

type InterfaceAttach struct {
	NetworkID string
	PortID    string
	FixedIP   *netip.Addr
	Tag       *string
}

type ServerInterface struct {
	PortID     string
	NetworkID  string
	MACAddress string
	PortState  string
	FixedIPs   []InterfaceFixedIP
	Tag        *string
}

type InterfaceFixedIP struct {
	SubnetID string
	Address  netip.Addr
}

// conflictFailure is all Nova reports of a Neutron conflict, because it keeps
// only the class name of an exception that is not its own.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/base.py#L374-L394
const conflictFailure = "Conflict"

const fixedIPInvalidOnHost = "The fixed IP associated with port %s is not compatible with the host."

var interfaceStates = []domain.Status{domain.StatusActive, domain.StatusPaused, domain.StatusShutoff}

func (s *Servers) ListInterfaces(projectID, serverID string) ([]ServerInterface, error) {
	tags, err := s.portTags(projectID, serverID)
	if err != nil {
		return nil, err
	}
	ports := s.networks.DevicePorts(projectID, serverID)
	interfaces := make([]ServerInterface, len(ports))
	for i, port := range ports {
		interfaces[i] = describeInterface(port)
		interfaces[i].Tag = tags[port.ID]
	}
	return interfaces, nil
}

func (s *Servers) GetInterface(projectID, serverID, portID string) (ServerInterface, error) {
	tags, err := s.portTags(projectID, serverID)
	if err != nil {
		return ServerInterface{}, err
	}
	port, err := s.networks.GetPort(projectID, portID)
	if err != nil {
		return ServerInterface{}, interfaceError(ErrPortNotFound, "Port id %s could not be found.", portID)
	}
	if port.DeviceID != serverID {
		return ServerInterface{}, interfaceError(ErrInterfaceNotAttached,
			"Instance %s does not have a port with id %s", serverID, portID)
	}
	described := describeInterface(port)
	described.Tag = tags[port.ID]
	return described, nil
}

func (s *Servers) portTags(projectID, serverID string) (map[string]*string, error) {
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	tags := make(map[string]*string, len(record.server.Ports))
	for _, port := range record.server.Ports {
		tags[port.ID] = port.Tag
	}
	return tags, nil
}

// AttachInterface allocates the port before the host looks the guest up, and
// releases it when the guest is gone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8655-L8695
func (s *Servers) AttachInterface(
	request ActionRequest, serverID string, spec InterfaceAttach,
) (_ ServerInterface, attachErr error) {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ServerInterface{}, ErrServerNotFound
	}
	if spec.NetworkID != "" && spec.PortID != "" {
		return ServerInterface{}, interfaceError(ErrInvalidInterfaceRequest,
			"Must not input both network_id and port_id")
	}
	if spec.FixedIP != nil && spec.NetworkID == "" {
		return ServerInterface{}, interfaceError(ErrInvalidInterfaceRequest,
			"Must input network_id when request IP address")
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return ServerInterface{}, err
	}
	if err := checkLaunchedState("attach_interface", *server, interfaceStates...); err != nil {
		return ServerInterface{}, err
	}
	s.compute.recordAction(record, request, domain.ActionAttachInterface)
	defer func() { s.compute.finishInterfaceAttach(record, spec.PortID, attachErr) }()

	networkID, err := s.interfaceNetwork(request, serverID, spec)
	if err != nil {
		return ServerInterface{}, err
	}
	caller := networkCaller(projectID, request.Admin)
	network, err := s.networks.VisibleNetwork(caller, networkID)
	if err != nil {
		return ServerInterface{}, s.missingInterfaceNetwork(spec, networkID)
	}
	if s.externalAttachForbidden(request, network) {
		return ServerInterface{}, interfaceError(ErrExternalNetworkAttach,
			"It is not allowed to create an interface on external network %s", network.ID)
	}
	if !network.PortSecurityDisabled && len(network.SubnetIDs) == 0 {
		return ServerInterface{}, interfaceError(ErrInvalidInterfaceRequest, securityGroupCannotBeApplied)
	}

	port, err := s.bindInterfacePort(caller, serverID, network.ID, spec)
	if err != nil {
		if errors.Is(err, ErrPortBindingFailed) && port.ID != "" {
			server.Ports = append(server.Ports, domain.ServerPort{ID: port.ID, Tag: spec.Tag})
		}
		return ServerInterface{}, err
	}
	attached := domain.ServerPort{ID: port.ID, Preserve: spec.PortID != "", Tag: spec.Tag}
	if record.guestGone {
		_, _ = s.deallocatePorts(request, serverID, []domain.ServerPort{attached})
		return ServerInterface{}, &InterfaceError{
			Kind: ErrInterfaceAttachFailed, exception: "InterfaceAttachFailed",
			Message: "Failed to attach network adapter device to " + serverID,
		}
	}
	server.Ports = append(server.Ports, attached)
	described := describeInterface(port)
	described.Tag = spec.Tag
	return described, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5619-L5657
func (s *Service) finishInterfaceAttach(record *serverRecord, portID string, err error) {
	switch {
	case err == nil || !record.server.Placed:
	case errors.Is(err, ErrPortNotFound):
		record.actions[len(record.actions)-1].Events = nil
	default:
		failure := err.Error()
		if fault := interfaceFault(portID, err); fault != nil {
			failure = fault.Message
			s.recordFault(record, *fault)
		}
		setEvents(record, failure, eventAttachInterface)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L80-L154
func interfaceFault(portID string, err error) *domain.Fault {
	if errors.Is(err, ErrPortBindingFailed) {
		return &domain.Fault{Code: 400, Message: fmt.Sprintf(
			"Binding failed for port %s, please check neutron logs for more information.", portID)}
	}
	if errors.Is(err, appnetwork.ErrPortOverQuota) {
		return &domain.Fault{Code: http.StatusRequestEntityTooLarge, Message: "Maximum number of ports exceeded"}
	}
	var unconnected *appnetwork.HostNotConnectedError
	if errors.As(err, &unconnected) {
		return &domain.Fault{Code: http.StatusInternalServerError, Message: conflictFailure}
	}
	var refused *InterfaceError
	if !errors.As(err, &refused) {
		return nil
	}
	fault := &domain.Fault{Code: 400, Message: refused.Message, Exception: refused.exception}
	switch {
	case refused.exception != "":
		fault.Code = 500
	case errors.Is(err, ErrNetworkNotFound):
		fault.Code = 404
	case errors.Is(err, ErrExternalNetworkAttach):
		fault.Code = 403
	}
	return fault
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2177-L2218
func (s *Servers) missingInterfaceNetwork(spec InterfaceAttach, networkID string) error {
	_, err := s.networks.VisibleNetwork(appnetwork.Caller{Admin: true}, networkID)
	if spec.NetworkID != "" && err != nil {
		const exception = "NetworkNotFoundClient"
		return &InterfaceError{Kind: ErrInterfaceNetworkUnknown, Message: exception, exception: exception}
	}
	return interfaceError(ErrNetworkNotFound, "Network %s could not be found.", networkID)
}

func (s *Servers) interfaceNetwork(request ActionRequest, serverID string, spec InterfaceAttach) (string, error) {
	projectID := request.ProjectID
	switch {
	case spec.PortID != "":
		port, err := s.networks.VisiblePort(networkCaller(projectID, request.Admin), spec.PortID)
		if err != nil {
			return "", interfaceError(ErrPortNotFound, "Port id %s could not be found.", spec.PortID)
		}
		if port.ProjectID != projectID {
			return "", interfaceError(ErrInvalidInterfaceRequest,
				"Port %s not usable for instance %s.", spec.PortID, serverID)
		}
		if port.DeviceID != "" {
			return "", interfaceError(ErrPortInUse, "Port %s is still in use.", spec.PortID)
		}
		return port.NetworkID, nil
	case spec.NetworkID != "":
		return spec.NetworkID, nil
	}
	available := s.networks.AvailableNetworks(projectID)
	switch len(available) {
	case 0:
		return "", interfaceError(ErrInvalidInterfaceRequest,
			"No specific network was requested and none are available for project '%s'.", projectID)
	case 1:
		return available[0].ID, nil
	default:
		return "", interfaceError(ErrInvalidInterfaceRequest,
			"Multiple possible networks found, use a Network ID to be more specific.")
	}
}

func (s *Servers) bindInterfacePort(
	caller appnetwork.Caller, serverID, networkID string, spec InterfaceAttach,
) (networkdomain.Port, error) {
	projectID := caller.ProjectID
	if spec.PortID != "" {
		port, failed, err := s.bindServerPort(projectID, spec.PortID, serverID)
		var incompatible *appnetwork.HostNotCompatibleError
		if errors.As(err, &incompatible) {
			return networkdomain.Port{}, interfaceError(ErrInvalidInterfaceRequest, fixedIPInvalidOnHost, spec.PortID)
		}
		var unconnected *appnetwork.HostNotConnectedError
		if errors.As(err, &unconnected) {
			return networkdomain.Port{}, unconnected
		}
		if err != nil {
			return networkdomain.Port{}, interfaceError(ErrPortInUse, "Port %s is still in use.", spec.PortID)
		}
		if failed {
			return port, ErrPortBindingFailed
		}
		return port, nil
	}
	port, err := s.networks.CreateDevicePort(
		caller, networkID, spec.FixedIP, nil, serverID, networkdomain.DeviceOwnerCompute)
	var incompatible *appnetwork.HostNotCompatibleError
	switch {
	case errors.Is(err, appnetwork.ErrPortOverQuota):
		return networkdomain.Port{}, fmt.Errorf("%w: %w", ErrPortLimitExceeded, err)
	case errors.As(err, &incompatible):
		return networkdomain.Port{}, interfaceError(ErrInvalidInterfaceRequest, fixedIPInvalidOnHost, incompatible.PortID)
	case errors.Is(err, networkdomain.ErrPortIPAlreadyAllocated):
		return networkdomain.Port{}, &InterfaceError{Kind: ErrFixedIPInUse, exception: "FixedIpAlreadyInUse",
			Message: fmt.Sprintf("Fixed IP %s is already in use.", spec.FixedIP)}
	case errors.Is(err, appnetwork.ErrPortInvalidIPForNetwork):
		return networkdomain.Port{}, interfaceError(ErrInterfaceFixedIPInvalid,
			"Invalid input received: Fixed IP %s is not a valid ip address for network %s.", spec.FixedIP, networkID)
	case errors.Is(err, networkdomain.ErrPortIPExhausted):
		return networkdomain.Port{}, &InterfaceError{Kind: ErrInvalidInterfaceRequest, exception: "NoMoreFixedIps",
			Message: "No fixed IP addresses available for network: " + networkID}
	case err != nil:
		return networkdomain.Port{}, err
	}
	return port, nil
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8725-L8752
func (s *Servers) DetachInterface(request ActionRequest, serverID, portID string) error {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkLaunchedState("detach_interface", *server, interfaceStates...); err != nil {
		return err
	}
	s.compute.recordAction(record, request, domain.ActionDetachInterface)

	index := slices.IndexFunc(server.Ports, func(port domain.ServerPort) bool { return port.ID == portID })
	if index < 0 {
		failure := fmt.Sprintf("Port %s is not attached", portID)
		setEvents(record, failure, eventDetachInterface)
		s.compute.recordFault(record, domain.Fault{Code: http.StatusNotFound, Message: failure})
		return nil
	}
	if record.guestGone {
		failure := "Failed to detach network adapter device from " + serverID
		setEvents(record, failure, eventDetachInterface)
		s.compute.recordFault(record, domain.Fault{Code: http.StatusBadRequest, Message: failure})
		return nil
	}
	if _, err := s.deallocatePorts(request, serverID, server.Ports[index:index+1]); err != nil {
		setEvents(record, conflictFailure, eventDetachInterface)
		s.compute.recordFault(record, domain.Fault{Code: http.StatusInternalServerError, Message: conflictFailure})
		return nil
	}
	server.Ports = slices.Delete(slices.Clone(server.Ports), index, index+1)
	return nil
}

func describeInterface(port networkdomain.Port) ServerInterface {
	described := ServerInterface{
		PortID:     port.ID,
		NetworkID:  port.NetworkID,
		MACAddress: port.MACAddress,
		PortState:  port.Status(),
		FixedIPs:   []InterfaceFixedIP{},
	}
	for _, fixed := range port.FixedIPs() {
		described.FixedIPs = append(described.FixedIPs, InterfaceFixedIP{SubnetID: fixed.SubnetID, Address: fixed.Address})
	}
	return described
}
