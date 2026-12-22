package network

import (
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortForwardingNotFound      = errors.New("port forwarding not found")
	ErrFloatingIPInUseByForwarding = errors.New("floating IP is in use by port forwarding resources")
	ErrPortForwardingNoBindingIP   = errors.New("port forwarding update has no internal IP address")
	ErrPortForwardingPorts         = errors.New("port forwarding ports cannot be compared")
	ErrPortForwardingRelation      = errors.New("port forwarding ranges are neither N-N nor 1-N")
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
	Key       string
	Existing  string
	Requested string
}

func (e *PortForwardingCollisionError) Error() string {
	return "There is a port collision with the " + e.Key + ". The following ranges collide: " +
		e.Existing + " and " + e.Requested
}

type PortForwardingInternalIPError struct{ FixedIPs []domain.FixedIP }

func (e *PortForwardingInternalIPError) Error() string {
	return "the internal IP is not on the internal port"
}

// PortForwardingConflictError reports another entry holding the same socket.
// External conflicts carry the floating address and Internal ones the port.
// A zero port stands for an entry that forwards a range.
type PortForwardingConflictError struct {
	FloatingAddress netip.Addr
	FloatingIPID    string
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

// PortNumber is a single port attribute. A zero value that is Set stands for
// an explicit null.
type PortNumber struct {
	Set   bool
	Value int
}

// PortRangeRequest is a port range attribute. Text keeps the requested form and
// is empty for null. Numeric marks a JSON number, which Neutron cannot compare.
type PortRangeRequest struct {
	Set     bool
	Text    string
	Numeric bool
	Range   domain.PortRange
}

type PortForwardingPorts struct {
	ExternalPort  PortNumber
	InternalPort  PortNumber
	ExternalRange PortRangeRequest
	InternalRange PortRangeRequest
}

type PortForwardingCreate struct {
	PortForwardingPorts
	InternalIP     netip.Addr
	Protocol       string
	InternalPortID string
	Description    string
}

type PortForwardingUpdate struct {
	PortForwardingPorts
	InternalIP     netip.Addr
	Protocol       *string
	InternalPortID *string
	Description    *string
}

// requestedPorts returns the range that Neutron compares for one side and its
// text. The text is empty when the request names neither attribute.
func requestedPorts(number PortNumber, portRange PortRangeRequest) (domain.PortRange, string, error) {
	switch {
	case portRange.Numeric:
		return domain.PortRange{}, "", ErrPortForwardingPorts
	case portRange.Text != "":
		return portRange.Range, portRange.Text, nil
	case !number.Set:
		return domain.PortRange{}, "", nil
	case number.Value == 0:
		return domain.PortRange{}, "", ErrPortForwardingPorts
	}
	ports := domain.PortRange{Start: number.Value, End: number.Value}
	return ports, ports.String(), nil
}

// storedPorts applies a request to stored ports. A single port wins over a range.
func storedPorts(current domain.PortRange, number PortNumber, portRange PortRangeRequest) domain.PortRange {
	if portRange.Text != "" {
		current = portRange.Range
	}
	if number.Value != 0 {
		current = domain.PortRange{Start: number.Value, End: number.Value}
	}
	return current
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

// PortForwardingListFilter matches the stored start and end of each range. A nil
// slice does not filter.
type PortForwardingListFilter struct {
	IDs             []string
	Protocols       []string
	InternalPortIDs []string
	ExternalStarts  []int
	ExternalEnds    []int
	InternalStarts  []int
	InternalEnds    []int
	Descriptions    []string
}

func (f PortForwardingListFilter) matches(forwarding domain.PortForwarding) bool {
	among := func(values []int, port int) bool { return values == nil || slices.Contains(values, port) }
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, forwarding.ID)) &&
		(len(f.Protocols) == 0 || slices.Contains(f.Protocols, forwarding.Protocol)) &&
		(len(f.InternalPortIDs) == 0 || slices.Contains(f.InternalPortIDs, forwarding.InternalPortID)) &&
		among(f.ExternalStarts, forwarding.ExternalPorts.Start) && among(f.ExternalEnds, forwarding.ExternalPorts.End) &&
		among(f.InternalStarts, forwarding.InternalPorts.Start) && among(f.InternalEnds, forwarding.InternalPorts.End) &&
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

// checkForwardingCollisions compares the requested ranges with the other
// entries. A side with an empty text is not compared.
func (s *Service) checkForwardingCollisions(
	forwarding domain.PortForwarding, request PortForwardingPorts,
) error {
	external, externalText, err := requestedPorts(request.ExternalPort, request.ExternalRange)
	if err != nil {
		return err
	}
	internal, internalText, err := requestedPorts(request.InternalPort, request.InternalRange)
	if err != nil {
		return err
	}
	if width := internal.End - internal.Start; width > 0 && width != external.End-external.Start {
		return ErrPortForwardingRelation
	}
	others := s.sortedForwardingsLocked(func(other domain.PortForwarding) bool {
		return other.ID != forwarding.ID && other.Protocol == forwarding.Protocol
	})
	for _, other := range others {
		if internalText != "" && other.InternalPortID == forwarding.InternalPortID &&
			other.InternalIP == forwarding.InternalIP && other.InternalPorts.Overlaps(internal) {
			return &PortForwardingCollisionError{
				Key: "internal_port_range", Existing: other.InternalPorts.String(), Requested: internalText,
			}
		}
	}
	for _, other := range others {
		if externalText != "" && other.FloatingIPID == forwarding.FloatingIPID &&
			other.ExternalPorts.Overlaps(external) {
			return &PortForwardingCollisionError{
				Key: "external_port_range", Existing: other.ExternalPorts.String(), Requested: externalText,
			}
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
	scope PortForwardingScope, floatingIPID string, request PortForwardingCreate, ifMatch ...*RevisionMatch,
) (domain.PortForwarding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	forwarding := domain.PortForwarding{
		FloatingIPID: floatingIPID, InternalPortID: request.InternalPortID, InternalIP: request.InternalIP,
		Protocol: request.Protocol, Description: request.Description,
		ExternalPorts: storedPorts(domain.PortRange{}, request.ExternalPort, request.ExternalRange),
		InternalPorts: storedPorts(domain.PortRange{}, request.InternalPort, request.InternalRange),
	}
	ports := request.PortForwardingPorts
	ports.ExternalPort.Set, ports.InternalPort.Set = true, true
	if err := s.checkForwardingCollisions(forwarding, ports); err != nil {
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
	if err := refuseRevision(ifMatch); err != nil {
		return domain.PortForwarding{}, err
	}
	forwarding.ID, err = s.allocateID(func(id string) bool {
		_, exists := s.portForwardings[id]
		return !exists
	})
	if err != nil {
		return domain.PortForwarding{}, err
	}
	if err := s.checkForwardingDuplicate(forwarding); err != nil {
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

	for _, key := range order.Keys {
		options.Sort = append(options.Sort, SortKey{Field: key.Key, Descending: key.Descending})
	}
	return paginate(forwardings, options, marker, portForwardingSortFields,
		func(forwarding domain.PortForwarding) string { return forwarding.ID }), nil
}

func (s *Service) UpdatePortForwarding(
	scope PortForwardingScope, floatingIPID, id string, changes PortForwardingUpdate, ifMatch ...*RevisionMatch,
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
	ports := changes.PortForwardingPorts
	if address.IsValid() {
		updated.InternalIP = address
	}
	if address.IsValid() || ports.InternalPort.Value != 0 {
		if ports.InternalPort.Value == 0 {
			ports.InternalPort.Value = original.InternalPorts.Single()
		}
		ports.InternalPort.Set = true
	}
	updated.ExternalPorts = storedPorts(original.ExternalPorts, ports.ExternalPort, ports.ExternalRange)
	updated.InternalPorts = storedPorts(original.InternalPorts, ports.InternalPort, ports.InternalRange)
	if changes.Protocol != nil {
		updated.Protocol = *changes.Protocol
	}
	if changes.Description != nil {
		updated.Description = *changes.Description
	}
	compared := func(number PortNumber, current domain.PortRange) int {
		if number.Set {
			return number.Value
		}
		return current.Single()
	}
	if err := s.checkForwardingUpdate(updated, compared(ports.ExternalPort, original.ExternalPorts),
		compared(ports.InternalPort, original.InternalPorts)); err != nil {
		return domain.PortForwarding{}, err
	}
	if ports.ExternalPort.Set || ports.InternalPort.Set || ports.ExternalRange.Set || ports.InternalRange.Set {
		if err := s.checkForwardingCollisions(updated, ports); err != nil {
			return domain.PortForwarding{}, err
		}
	}
	if changes != (PortForwardingUpdate{}) {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.PortForwarding{}, err
		}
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

func (s *Service) checkForwardingUpdate(updated domain.PortForwarding, externalPort, internalPort int) error {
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
		if other.ExternalPorts.Single() == externalPort {
			return &PortForwardingConflictError{
				FloatingAddress: s.floatingIPs[updated.FloatingIPID].FloatingAddress,
				ExternalPort:    externalPort,
			}
		}
		if other.InternalPortID == updated.InternalPortID && other.InternalIP == updated.InternalIP &&
			other.InternalPorts.Single() == internalPort {
			return &PortForwardingConflictError{
				InternalPortID: other.InternalPortID, InternalIP: other.InternalIP, InternalPort: internalPort,
			}
		}
	}
	return nil
}

// checkForwardingDuplicate applies the two uniqueness constraints of the stored
// ranges.
func (s *Service) checkForwardingDuplicate(updated domain.PortForwarding) error {
	for _, other := range s.portForwardings {
		if other.ID == updated.ID || other.Protocol != updated.Protocol {
			continue
		}
		if other.FloatingIPID == updated.FloatingIPID && other.ExternalPorts == updated.ExternalPorts {
			return &PortForwardingConflictError{
				FloatingIPID: other.FloatingIPID, ExternalPort: other.ExternalPorts.Single(), Protocol: other.Protocol,
			}
		}
		if other.InternalPortID == updated.InternalPortID && other.InternalIP == updated.InternalIP &&
			other.InternalPorts == updated.InternalPorts {
			return &PortForwardingConflictError{
				InternalPortID: other.InternalPortID, InternalIP: other.InternalIP,
				InternalPort: other.InternalPorts.Single(), Protocol: other.Protocol,
			}
		}
	}
	return nil
}

func (s *Service) DeletePortForwarding(scope PortForwardingScope, floatingIPID, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.forwardingParentLocked(scope, floatingIPID); err != nil {
		return err
	}
	forwarding, err := s.portForwardingLocked(floatingIPID, id)
	if err != nil {
		return err
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	s.removePortForwarding(forwarding)
	return nil
}
