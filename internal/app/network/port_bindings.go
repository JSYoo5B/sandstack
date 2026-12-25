package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortBindingOwner   = errors.New("port owner does not support port bindings")
	ErrPortBindingMissing = errors.New("port binding not found")
	ErrPortBindingExists  = errors.New("port binding already exists")
	ErrPortBindingActive  = errors.New("port binding is already active")
	ErrPortBindingFailed  = errors.New("port binding failed")
	// ErrPortBindingState reports a state that Neutron answers with a server error.
	ErrPortBindingState = errors.New("port bindings are inconsistent")
)

// HostBinding is one of the bindings a port has, at most one of them active.
type HostBinding struct {
	domain.PortBinding
	Active bool
}

// HostBindingChange holds the attributes of a binding request. ProfileRefusal
// applies only when the profile would change.
type HostBindingChange struct {
	Host           string
	NullHost       bool
	VNICType       *string
	Profile        string
	ProfileRefusal error
}

type HostBindingFilter struct {
	Hosts     []string
	VIFTypes  []string
	VNICTypes []string
	Statuses  []string
}

func (b HostBinding) Status() string {
	if b.Active {
		return "ACTIVE"
	}
	return "INACTIVE"
}

func (f HostBindingFilter) matches(binding HostBinding) bool {
	matches := func(values []string, value string) bool {
		return len(values) == 0 || slices.Contains(values, value)
	}
	return matches(f.Hosts, binding.Host) && matches(f.VIFTypes, binding.VIFType()) &&
		matches(f.VNICTypes, binding.VNIC()) && matches(f.Statuses, binding.Status())
}

func (c HostBindingChange) apply(binding *domain.PortBinding) (bool, error) {
	changed := false
	if c.Host != "" && c.Host != binding.Host {
		binding.Host = c.Host
		changed = true
	}
	if c.VNICType != nil && *c.VNICType != binding.VNIC() {
		binding.VNICType = *c.VNICType
		changed = true
	}
	if c.Profile != binding.Profile {
		if c.ProfileRefusal != nil {
			return false, c.ProfileRefusal
		}
		binding.Profile = c.Profile
		changed = true
	}
	return changed, nil
}

func hostBindings(port domain.Port) []HostBinding {
	var bindings []HostBinding
	if !port.ActiveBindingDeleted {
		bindings = append(bindings, HostBinding{PortBinding: port.Binding, Active: true})
	}
	for _, binding := range port.InactiveBindings {
		bindings = append(bindings, HostBinding{PortBinding: binding})
	}
	return bindings
}

func findHostBinding(port domain.Port, host string) (HostBinding, bool) {
	bindings := hostBindings(port)
	index := slices.IndexFunc(bindings, func(binding HostBinding) bool { return binding.Host == host })
	if index < 0 {
		return HostBinding{}, false
	}
	return bindings[index], true
}

func hasInactiveBinding(port domain.Port, host string) bool {
	return slices.ContainsFunc(port.InactiveBindings, func(binding domain.PortBinding) bool {
		return binding.Host == host
	})
}

// bindPortTo moves the active binding of a port to the host, in place of an
// inactive binding there.
func bindPortTo(port *domain.Port, host string) {
	changed := port.Binding.Host != host
	port.Binding.Host = host
	port.Binding.Rebind(changed)
	port.InactiveBindings = slices.DeleteFunc(slices.Clone(port.InactiveBindings),
		func(binding domain.PortBinding) bool { return binding.Host == host })
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2776-L2783
func (s *Service) multipleBindingPort(portID string) (domain.Port, error) {
	port, found := s.ports[portID]
	if !found {
		return domain.Port{}, ErrPortNotFound
	}
	if !strings.HasPrefix(port.DeviceOwner, "compute:") && !strings.HasPrefix(port.DeviceOwner, "manila:") {
		return domain.Port{}, ErrPortBindingOwner
	}
	return clonePort(port), nil
}

func (s *Service) savePortBindings(port domain.Port) {
	s.revise(&port.StandardAttributes)
	before := s.ports[port.ID]
	s.ports[port.ID] = port
	s.replugTrunk(before)
}

func (s *Service) ListPortBindings(
	portID string, filter HostBindingFilter, options PageOptions,
) (Page[HostBinding], error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, err := s.multipleBindingPort(portID)
	if err != nil {
		return Page[HostBinding]{}, err
	}
	if options.Marker != "" && options.Limit > 0 {
		return Page[HostBinding]{}, ErrPortBindingState
	}
	bindings := slices.DeleteFunc(hostBindings(port), func(binding HostBinding) bool {
		return !filter.matches(binding)
	})
	return paginate(bindings, options, nil, nil, func(binding HostBinding) string { return binding.Host }), nil
}

func (s *Service) GetPortBinding(portID, host string) (HostBinding, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, err := s.multipleBindingPort(portID)
	if err != nil {
		return HostBinding{}, err
	}
	binding, found := findHostBinding(port, host)
	if !found {
		return HostBinding{}, ErrPortBindingMissing
	}
	return binding, nil
}

// CreatePortBinding adds an inactive binding, which is stored only once it is
// bound, or the active binding of a port that lost its own.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2828-L2874
func (s *Service) CreatePortBinding(portID string, create HostBindingChange) (HostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, err := s.multipleBindingPort(portID)
	if errors.Is(err, ErrPortNotFound) {
		return HostBinding{}, ErrPortBindingState
	}
	if err != nil {
		return HostBinding{}, err
	}
	if _, found := findHostBinding(port, create.Host); found {
		if create.NullHost {
			return HostBinding{}, ErrPortBindingState
		}
		return HostBinding{}, ErrPortBindingExists
	}
	var binding domain.PortBinding
	if _, err := create.apply(&binding); err != nil {
		return HostBinding{}, err
	}
	if err := fitsText(binding.Host, maximumBindingHost); err != nil {
		return HostBinding{}, err
	}
	failed := binding.VIFType() == domain.VIFTypeBindingFailed
	created := HostBinding{PortBinding: binding, Active: port.ActiveBindingDeleted}
	switch {
	case created.Active:
		port.Binding = binding
		port.ActiveBindingDeleted = false
	case failed:
		return HostBinding{}, ErrPortBindingFailed
	default:
		port.InactiveBindings = append(port.InactiveBindings, binding)
	}
	s.savePortBindings(port)
	if failed {
		return HostBinding{}, ErrPortBindingFailed
	}
	return created, nil
}

// UpdatePortBinding rebinds an active binding, whose failure is stored. An
// inactive binding keeps its bound state, and Neutron cannot store one that it
// has to bind again.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2910-L2941
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L720-L741
func (s *Service) UpdatePortBinding(
	portID, host string, changes HostBindingChange, ifMatch ...*RevisionMatch,
) (HostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, err := s.multipleBindingPort(portID)
	if err != nil {
		return HostBinding{}, err
	}
	binding, found := findHostBinding(port, host)
	if !found {
		return HostBinding{}, ErrPortBindingMissing
	}
	unbound := binding.VIFType() == domain.VIFTypeUnbound
	changed, err := changes.apply(&binding.PortBinding)
	if err != nil {
		return HostBinding{}, err
	}
	if binding.Host != host {
		if _, taken := findHostBinding(port, binding.Host); taken {
			return HostBinding{}, ErrPortBindingState
		}
	}
	if !binding.Active && unbound && binding.Host != "" {
		return HostBinding{}, ErrPortBindingState
	}
	if binding.Active {
		changed = changed || binding.Cleared
		binding.Rebind(changed)
	} else if changed {
		binding.Bound = true
	}
	if changed {
		if err := refuseRevision(ifMatch); err != nil {
			return HostBinding{}, err
		}
		if binding.Active {
			port.Binding = binding.PortBinding
		} else {
			index := slices.IndexFunc(port.InactiveBindings, func(inactive domain.PortBinding) bool {
				return inactive.Host == host
			})
			port.InactiveBindings[index] = binding.PortBinding
		}
		s.savePortBindings(port)
	}
	if binding.VIFType() == domain.VIFTypeBindingFailed {
		return HostBinding{}, ErrPortBindingFailed
	}
	return binding, nil
}

// ActivatePortBinding swaps the active binding, which is unbound, for the
// inactive one on the host. Neither is bound again.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2945-L2994
func (s *Service) ActivatePortBinding(portID, host string, ifMatch ...*RevisionMatch) (HostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, err := s.multipleBindingPort(portID)
	if err != nil {
		return HostBinding{}, err
	}
	binding, found := findHostBinding(port, host)
	switch {
	case !found:
		return HostBinding{}, ErrPortBindingMissing
	case binding.Active:
		return HostBinding{}, ErrPortBindingActive
	case port.ActiveBindingDeleted:
		return HostBinding{}, ErrPortBindingState
	}
	if err := refuseRevision(ifMatch); err != nil {
		return HostBinding{}, err
	}
	previous := port.Binding
	previous.Cleared = true
	previous.Bound = false
	port.InactiveBindings = slices.DeleteFunc(port.InactiveBindings, func(inactive domain.PortBinding) bool {
		return inactive.Host == host
	})
	port.InactiveBindings = append(port.InactiveBindings, previous)
	port.Binding = binding.PortBinding
	s.savePortBindings(port)
	binding.Active = true
	return binding, nil
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2998-L3018
func (s *Service) DeletePortBinding(portID, host string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, err := s.multipleBindingPort(portID)
	if err != nil {
		return err
	}
	binding, found := findHostBinding(port, host)
	if !found {
		return ErrPortBindingMissing
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	if binding.Active {
		port.ActiveBindingDeleted = true
	} else {
		port.InactiveBindings = slices.DeleteFunc(port.InactiveBindings, func(inactive domain.PortBinding) bool {
			return inactive.Host == host
		})
	}
	s.savePortBindings(port)
	return nil
}
