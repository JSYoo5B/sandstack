package network

import "errors"

var ErrPortUpdateUnavailable = errors.New("port update is temporarily unavailable")

// SetPortUpdateUnavailable arms or cancels one eligible client update failure.
// Repeated enables leave one pending failure, and internal updates bypass it.
func (s *Service) SetPortUpdateUnavailable(portID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.ports[portID]; !exists {
		return ErrPortNotFound
	}
	if enabled {
		s.portUpdateUnavailable[portID] = struct{}{}
	} else {
		delete(s.portUpdateUnavailable, portID)
		s.forgetTrunkPort(portID)
	}
	return nil
}

// deletePort runs with the write lock held and prevents a deleted port's fault
// from leaking to another resource if an injected generator later reuses its ID.
func (s *Service) deletePort(portID string) {
	s.removePortForwardings(portID, nil)
	delete(s.ports, portID)
	delete(s.portUpdateUnavailable, portID)
}
