package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrDetailUnavailable = errors.New("network detail is temporarily unavailable")

// GetDetail consumes a pending outage only after checking network visibility.
// Other application operations use Get without consuming the scheduled failure.
func (s *Service) GetDetail(projectID, networkID string) (domain.Network, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, ok := s.networks[networkID]
	if !ok || !s.visibleNetwork(network, projectID) {
		return domain.Network{}, ErrNetworkNotFound
	}
	if s.detailUnavailable[networkID] {
		delete(s.detailUnavailable, networkID)
		return domain.Network{}, ErrDetailUnavailable
	}
	if stale, exists := s.staleDetails[networkID]; exists {
		return snapshot(stale), nil
	}
	return snapshot(network), nil
}

// SetUnavailableDetail schedules or cancels one matching detail-read failure.
func (s *Service) SetUnavailableDetail(networkID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.networks[networkID]; !exists {
		return ErrNetworkNotFound
	}
	if enabled {
		s.detailUnavailable[networkID] = true
	} else {
		delete(s.detailUnavailable, networkID)
	}
	return nil
}
