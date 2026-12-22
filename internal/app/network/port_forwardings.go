package network

import (
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortForwardingNotFound      = errors.New("port forwarding not found")
	ErrFloatingIPInUseByForwarding = errors.New("floating IP is in use by port forwarding resources")
	ErrPortForwardingNoBindingIP   = errors.New("port forwarding update has no internal IP address")
)

type PortForwardingBindingError struct {
	FloatingAddress netip.Addr
	FloatingIPID    string
	PortID          string
	FixedIP         netip.Addr
}

func (e *PortForwardingBindingError) Error() string {
	return "Cannot create port forwarding to floating IP " + e.FloatingAddress.String() + " (" + e.FloatingIPID +
		") with port " + e.PortID + " using fixed IP " + e.FixedIP.String() +
		", as that port already has a binding floating IP."
}

type PortForwardingAssociatedError struct {
	FloatingAddress netip.Addr
	FloatingIPID    string
	PortID          string
	FixedIP         netip.Addr
	NetworkID       string
}

func (e *PortForwardingAssociatedError) Error() string {
	return "Cannot associate floating IP " + e.FloatingAddress.String() + " (" + e.FloatingIPID +
		") with port " + e.PortID + " using fixed IP " + e.FixedIP.String() +
		", as that fixed IP already has a floating IP on external network " + e.NetworkID + "."
}

type PortForwardingNoIPv4Error struct{ PortID string }

func (e *PortForwardingNoIPv4Error) Error() string {
	return "port " + e.PortID + " has no IPv4 address"
}

type PortForwardingIPMismatchError struct {
	Address  netip.Addr
	PortID   string
	FixedIPs []domain.FixedIP
}

func (e *PortForwardingIPMismatchError) Error() string {
	return "address " + e.Address.String() + " is not on port " + e.PortID
}

type PortForwardingUnreachableError struct {
	NetworkID    string
	SubnetID     string
	PortID       string
	FloatingIPID string
}

func (e *PortForwardingUnreachableError) Error() string {
	return "external network " + e.NetworkID + " is not reachable from subnet " + e.SubnetID
}

type PortForwardingCollisionError struct {
	Key  string
	Port int
}

func (e *PortForwardingCollisionError) Error() string {
	ports := strconv.Itoa(e.Port) + ":" + strconv.Itoa(e.Port)
	return "There is a port collision with the " + e.Key + ". The following ranges collide: " + ports + " and " + ports
}

type PortForwardingInternalIPError struct{ FixedIPs []domain.FixedIP }

func (e *PortForwardingInternalIPError) Error() string {
	return "the internal IP is not on the internal port"
}

// PortForwardingConflictError reports another entry holding the same socket.
// External conflicts carry the floating address and Internal ones the port.
type PortForwardingConflictError struct {
	FloatingAddress netip.Addr
	ExternalPort    int
	InternalPortID  string
	InternalIP      netip.Addr
	InternalPort    int
	Protocol        string
}

func (e *PortForwardingConflictError) Error() string { return "conflicting port forwarding" }

type PortForwardingScope struct {
	ProjectID   string
	AllProjects bool
}

type PortForwardingCreate struct {
	ExternalPort   int
	InternalPort   int
	InternalIP     netip.Addr
	Protocol       string
	InternalPortID string
	Description    string
}

type PortForwardingUpdate struct {
	ExternalPort   *int
	InternalPort   *int
	InternalIP     netip.Addr
	Protocol       *string
	InternalPortID *string
	Description    *string
}

type PortForwardingListOrder struct {
	Keys []PortForwardingSortKey
}

type PortForwardingSortKey struct {
	Key        string
	Descending bool
}

func (o PortForwardingListOrder) compare(a, b domain.PortForwarding) int {
	for _, key := range o.Keys {
		var result int
		switch key.Key {
		case "protocol":
			result = strings.Compare(a.Protocol, b.Protocol)
		case "id":
			result = strings.Compare(a.ID, b.ID)
		}
		if key.Descending {
			result = -result
		}
		if result != 0 {
			return result
		}
	}
	return strings.Compare(a.ID, b.ID)
}

type PortForwardingListFilter struct {
	IDs             []string
	Protocols       []string
	InternalPortIDs []string
	ExternalPorts   []int
	Descriptions    []string
}

func (f PortForwardingListFilter) matches(forwarding domain.PortForwarding) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, forwarding.ID)) &&
		(len(f.Protocols) == 0 || slices.Contains(f.Protocols, forwarding.Protocol)) &&
		(len(f.InternalPortIDs) == 0 || slices.Contains(f.InternalPortIDs, forwarding.InternalPortID)) &&
		(len(f.ExternalPorts) == 0 || slices.Contains(f.ExternalPorts, forwarding.ExternalPort)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, forwarding.Description))
}

// FloatingIPPortForwardings returns the forwardings shown on a floating IP.
func (s *Service) FloatingIPPortForwardings(floatingIPID string) []domain.PortForwarding {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.sortedForwardingsLocked(func(forwarding domain.PortForwarding) bool {
		return forwarding.FloatingIPID == floatingIPID
	})
}

// PortForwardingParentTarget describes the floating IP that owns the forwardings.
func (s *Service) PortForwardingParentTarget(floatingIPID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	floatingIP, found := s.floatingIPs[floatingIPID]
	if !found {
		return nil, false
	}
	return policy.Target{"ext_parent:project_id": floatingIP.ProjectID}, true
}

func (s *Service) forwardingParentLocked(scope PortForwardingScope, floatingIPID string) (domain.FloatingIP, error) {
	floatingIP, ok := s.floatingIPs[floatingIPID]
	if !ok || (!scope.AllProjects && floatingIP.ProjectID != scope.ProjectID) {
		return domain.FloatingIP{}, ErrFloatingIPNotFound
	}
	return floatingIP, nil
}

func (s *Service) portForwardingLocked(floatingIPID, id string) (domain.PortForwarding, error) {
	forwarding, ok := s.portForwardings[id]
	if !ok || forwarding.FloatingIPID != floatingIPID {
		return domain.PortForwarding{}, ErrPortForwardingNotFound
	}
	return forwarding, nil
}

// sortedForwardingsLocked returns the matching forwardings in ID order.
func (s *Service) sortedForwardingsLocked(match func(domain.PortForwarding) bool) []domain.PortForwarding {
	forwardings := []domain.PortForwarding{}
	for _, forwarding := range s.portForwardings {
		if match(forwarding) {
			forwardings = append(forwardings, forwarding)
		}
	}
	slices.SortFunc(forwardings, PortForwardingListOrder{}.compare)
	return forwardings
}

func (s *Service) floatingIPForwarded(floatingIPID string) bool {
	for _, forwarding := range s.portForwardings {
		if forwarding.FloatingIPID == floatingIPID {
			return true
		}
	}
	return false
}

func (s *Service) checkForwardingBinding(portID string, fixedIP netip.Addr) error {
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.PortID != portID {
			continue
		}
		if !fixedIP.IsValid() {
			return ErrPortForwardingNoBindingIP
		}
		return &PortForwardingBindingError{
			FloatingAddress: floatingIP.FloatingAddress, FloatingIPID: floatingIP.ID,
			PortID: portID, FixedIP: fixedIP,
		}
	}
	return nil
}

func (s *Service) checkForwardingCollisions(
	forwarding domain.PortForwarding, internal, external bool,
) error {
	for _, other := range s.portForwardings {
		if internal && other.ID != forwarding.ID && other.InternalPortID == forwarding.InternalPortID &&
			other.Protocol == forwarding.Protocol && other.InternalIP == forwarding.InternalIP &&
			other.InternalPort == forwarding.InternalPort {
			return &PortForwardingCollisionError{Key: "internal_port_range", Port: forwarding.InternalPort}
		}
	}
	for _, other := range s.portForwardings {
		if external && other.ID != forwarding.ID && other.FloatingIPID == forwarding.FloatingIPID &&
			other.Protocol == forwarding.Protocol && other.ExternalPort == forwarding.ExternalPort {
			return &PortForwardingCollisionError{Key: "external_port_range", Port: forwarding.ExternalPort}
		}
	}
	return nil
}

// forwardingPort resolves the internal port and selects its first IPv4 address
// when the request names none.
func (s *Service) forwardingPort(
	scope PortForwardingScope, portID string, address netip.Addr,
) (domain.Port, domain.FixedIP, error) {
	port, ok := s.ports[portID]
	if !ok || (!scope.AllProjects && port.ProjectID != scope.ProjectID &&
		s.networks[port.NetworkID].ProjectID != scope.ProjectID) {
		return domain.Port{}, domain.FixedIP{}, ErrPortNotFound
	}
	var ipv4 []domain.FixedIP
	for _, fixedIP := range port.FixedIPs() {
		if fixedIP.Address.Is4() {
			ipv4 = append(ipv4, fixedIP)
		}
	}
	if len(ipv4) == 0 {
		return domain.Port{}, domain.FixedIP{}, &PortForwardingNoIPv4Error{PortID: portID}
	}
	if !address.IsValid() {
		return port, ipv4[0], nil
	}
	index := slices.IndexFunc(ipv4, func(fixedIP domain.FixedIP) bool { return fixedIP.Address == address })
	if index < 0 {
		return domain.Port{}, domain.FixedIP{}, &PortForwardingIPMismatchError{
			Address: address, PortID: portID, FixedIPs: ipv4,
		}
	}
	return port, ipv4[index], nil
}

func (s *Service) forwardingRouter(
	floatingIP domain.FloatingIP, port domain.Port, internal domain.FixedIP,
) (string, error) {
	if floatingIP.RouterID != "" {
		return floatingIP.RouterID, nil
	}
	routerID, err := s.floatingIPRouter(port.NetworkID, internal, floatingIP.FloatingNetworkID)
	if err != nil {
		return "", &PortForwardingUnreachableError{
			NetworkID: floatingIP.FloatingNetworkID, SubnetID: internal.SubnetID,
			PortID: port.ID, FloatingIPID: floatingIP.ID,
		}
	}
	return routerID, nil
}

// reviseForwardingParents bumps the floating IP and internal ports of a changed
// forwarding and derives the floating IP status.
func (s *Service) reviseForwardingParents(floatingIPID string, portIDs ...string) {
	if floatingIP, ok := s.floatingIPs[floatingIPID]; ok {
		s.revise(&floatingIP.StandardAttributes)
		s.storeFloatingIP(floatingIP)
	}
	for _, portID := range slices.Compact(portIDs) {
		if port, ok := s.ports[portID]; ok {
			s.revise(&port.StandardAttributes)
			s.ports[portID] = port
		}
	}
}

func (s *Service) removePortForwarding(forwarding domain.PortForwarding) {
	delete(s.portForwardings, forwarding.ID)
	if floatingIP, ok := s.floatingIPs[forwarding.FloatingIPID]; ok && !s.floatingIPForwarded(floatingIP.ID) {
		floatingIP.RouterID = ""
		s.floatingIPs[floatingIP.ID] = floatingIP
	}
	s.reviseForwardingParents(forwarding.FloatingIPID, forwarding.InternalPortID)
}

// removePortForwardings drops the forwardings of a port whose address is not kept.
func (s *Service) removePortForwardings(portID string, kept []domain.FixedIP) {
	for _, forwarding := range s.sortedForwardingsLocked(func(forwarding domain.PortForwarding) bool {
		return forwarding.InternalPortID == portID &&
			!slices.ContainsFunc(kept, func(fixedIP domain.FixedIP) bool { return fixedIP.Address == forwarding.InternalIP })
	}) {
		s.removePortForwarding(forwarding)
	}
}

func (s *Service) CreatePortForwarding(
	scope PortForwardingScope, floatingIPID string, request PortForwardingCreate,
) (domain.PortForwarding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	forwarding := domain.PortForwarding{
		FloatingIPID: floatingIPID, InternalPortID: request.InternalPortID, InternalIP: request.InternalIP,
		Protocol: request.Protocol, ExternalPort: request.ExternalPort, InternalPort: request.InternalPort,
		Description: request.Description,
	}
	if err := s.checkForwardingCollisions(forwarding, true, true); err != nil {
		return domain.PortForwarding{}, err
	}
	if err := s.checkForwardingBinding(request.InternalPortID, request.InternalIP); err != nil {
		return domain.PortForwarding{}, err
	}
	floatingIP, err := s.forwardingParentLocked(scope, floatingIPID)
	if err != nil {
		return domain.PortForwarding{}, err
	}
	if floatingIP.PortID != "" {
		return domain.PortForwarding{}, &PortForwardingAssociatedError{
			FloatingAddress: floatingIP.FloatingAddress, FloatingIPID: floatingIP.ID,
			PortID: request.InternalPortID, FixedIP: request.InternalIP, NetworkID: floatingIP.FloatingNetworkID,
		}
	}
	port, internal, err := s.forwardingPort(scope, request.InternalPortID, request.InternalIP)
	if err != nil {
		return domain.PortForwarding{}, err
	}
	routerID, err := s.forwardingRouter(floatingIP, port, internal)
	if err != nil {
		return domain.PortForwarding{}, err
	}
	forwarding.ID, err = s.allocateID(func(id string) bool {
		_, exists := s.portForwardings[id]
		return !exists
	})
	if err != nil {
		return domain.PortForwarding{}, err
	}
	floatingIP.RouterID = routerID
	s.floatingIPs[floatingIPID] = floatingIP
	s.portForwardings[forwarding.ID] = forwarding
	s.reviseForwardingParents(floatingIPID, forwarding.InternalPortID)
	return forwarding, nil
}

func (s *Service) GetPortForwarding(
	scope PortForwardingScope, floatingIPID, id string,
) (domain.PortForwarding, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, err := s.forwardingParentLocked(scope, floatingIPID); err != nil {
		return domain.PortForwarding{}, err
	}
	return s.portForwardingLocked(floatingIPID, id)
}

func (s *Service) ListPortForwardingsPage(
	scope PortForwardingScope, floatingIPID string,
	filter PortForwardingListFilter, order PortForwardingListOrder, options PageOptions,
) (Page[domain.PortForwarding], error) {
	s.mu.RLock()
	if _, err := s.forwardingParentLocked(scope, floatingIPID); err != nil {
		s.mu.RUnlock()
		return Page[domain.PortForwarding]{}, err
	}
	var marker *domain.PortForwarding
	if forwarding, ok := s.portForwardings[options.Marker]; ok && options.Limit > 0 {
		marker = &forwarding
	}
	forwardings := s.sortedForwardingsLocked(func(forwarding domain.PortForwarding) bool {
		return forwarding.FloatingIPID == floatingIPID && filter.matches(forwarding)
	})
	s.mu.RUnlock()

	return paginate(forwardings, options, marker, order.compare,
		func(forwarding domain.PortForwarding) string { return forwarding.ID }), nil
}

func (s *Service) UpdatePortForwarding(
	scope PortForwardingScope, floatingIPID, id string, changes PortForwardingUpdate,
) (domain.PortForwarding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if changes.InternalPortID != nil {
		if err := s.checkForwardingBinding(*changes.InternalPortID, changes.InternalIP); err != nil {
			return domain.PortForwarding{}, err
		}
	}
	if _, err := s.forwardingParentLocked(scope, floatingIPID); err != nil {
		return domain.PortForwarding{}, err
	}
	original, err := s.portForwardingLocked(floatingIPID, id)
	if err != nil {
		return domain.PortForwarding{}, err
	}
	updated := original
	address := changes.InternalIP
	if changes.InternalPortID != nil {
		updated.InternalPortID = *changes.InternalPortID
		if updated.InternalPortID != original.InternalPortID {
			_, internal, err := s.forwardingPort(scope, updated.InternalPortID, address)
			if err != nil {
				return domain.PortForwarding{}, err
			}
			address = internal.Address
		}
	}
	if address.IsValid() {
		updated.InternalIP = address
	}
	if changes.InternalPort != nil {
		updated.InternalPort = *changes.InternalPort
	}
	if changes.ExternalPort != nil {
		updated.ExternalPort = *changes.ExternalPort
	}
	if changes.Protocol != nil {
		updated.Protocol = *changes.Protocol
	}
	if changes.Description != nil {
		updated.Description = *changes.Description
	}
	if err := s.checkForwardingUpdate(updated); err != nil {
		return domain.PortForwarding{}, err
	}
	internal := address.IsValid() || changes.InternalPort != nil
	if err := s.checkForwardingCollisions(updated, internal, changes.ExternalPort != nil); err != nil {
		return domain.PortForwarding{}, err
	}
	if err := s.checkForwardingDuplicate(updated); err != nil {
		return domain.PortForwarding{}, err
	}
	if updated != original {
		s.portForwardings[id] = updated
		s.reviseForwardingParents(floatingIPID, original.InternalPortID, updated.InternalPortID)
	}
	return updated, nil
}

func (s *Service) checkForwardingUpdate(updated domain.PortForwarding) error {
	port, ok := s.ports[updated.InternalPortID]
	if !ok {
		return ErrPortNotFound
	}
	if !slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
		return fixedIP.Address == updated.InternalIP
	}) {
		return &PortForwardingInternalIPError{FixedIPs: port.FixedIPs()}
	}
	for _, other := range s.sortedForwardingsLocked(func(other domain.PortForwarding) bool {
		return other.ID != updated.ID && other.FloatingIPID == updated.FloatingIPID && other.Protocol == updated.Protocol
	}) {
		if other.ExternalPort == updated.ExternalPort {
			return &PortForwardingConflictError{
				FloatingAddress: s.floatingIPs[updated.FloatingIPID].FloatingAddress,
				ExternalPort:    other.ExternalPort,
			}
		}
		if other.InternalPortID == updated.InternalPortID && other.InternalIP == updated.InternalIP &&
			other.InternalPort == updated.InternalPort {
			return &PortForwardingConflictError{
				InternalPortID: other.InternalPortID, InternalIP: other.InternalIP, InternalPort: other.InternalPort,
			}
		}
	}
	return nil
}

// checkForwardingDuplicate applies the internal socket uniqueness that spans
// floating IPs.
func (s *Service) checkForwardingDuplicate(updated domain.PortForwarding) error {
	for _, other := range s.portForwardings {
		if other.ID != updated.ID && other.Protocol == updated.Protocol &&
			other.InternalPortID == updated.InternalPortID && other.InternalIP == updated.InternalIP &&
			other.InternalPort == updated.InternalPort {
			return &PortForwardingConflictError{
				InternalPortID: other.InternalPortID, InternalIP: other.InternalIP,
				InternalPort: other.InternalPort, Protocol: other.Protocol,
			}
		}
	}
	return nil
}

func (s *Service) DeletePortForwarding(scope PortForwardingScope, floatingIPID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.forwardingParentLocked(scope, floatingIPID); err != nil {
		return err
	}
	forwarding, err := s.portForwardingLocked(floatingIPID, id)
	if err != nil {
		return err
	}
	s.removePortForwarding(forwarding)
	return nil
}
