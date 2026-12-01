package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrFloatingIPDetailUnavailable = errors.New("floating IP detail temporarily unavailable")

// GetFloatingIPDetail consumes one pending failure after checking ownership.
// GetFloatingIP remains independent for internal floating IP lookups.
func (s *Service) GetFloatingIPDetail(projectID, floatingIPID string) (domain.FloatingIP, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	floatingIP, exists := s.floatingIPs[floatingIPID]
	if !exists || floatingIP.ProjectID != projectID {
		return domain.FloatingIP{}, ErrFloatingIPNotFound
	}
	if _, pending := s.fipDetailUnavailable[floatingIPID]; pending {
		delete(s.fipDetailUnavailable, floatingIPID)
		return domain.FloatingIP{}, ErrFloatingIPDetailUnavailable
	}
	return cloneFloatingIP(floatingIP), nil
}

// SetFloatingIPUnavailableDetail arms or cancels one floating IP detail failure.
// Repeated enables keep one pending failure for the existing floating IP.
func (s *Service) SetFloatingIPUnavailableDetail(floatingIPID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.floatingIPs[floatingIPID]; !exists {
		return ErrFloatingIPNotFound
	}
	if enabled {
		s.fipDetailUnavailable[floatingIPID] = struct{}{}
	} else {
		delete(s.fipDetailUnavailable, floatingIPID)
	}
	return nil
}
