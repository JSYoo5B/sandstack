package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrListUnavailable = errors.New("network list is temporarily unavailable")

// GetListPage consumes one requesting-project failure after marker validation.
// Internal list and network-selection queries remain independent of this fault.
func (s *Service) GetListPage(
	projectID string, filter ListFilter, options NetworkPageOptions,
) (Page[domain.Network], error) {
	s.mu.Lock()
	if _, err := s.networkListMarkerLocked(projectID, filter.AllProjects, options.PageOptions); err != nil {
		s.mu.Unlock()
		return Page[domain.Network]{}, err
	}
	if _, pending := s.unavailableLists[projectID]; pending {
		delete(s.unavailableLists, projectID)
		s.mu.Unlock()
		return Page[domain.Network]{}, ErrListUnavailable
	}
	s.mu.Unlock()

	return s.ListNetworksPage(projectID, filter, options)
}

// SetUnavailableList arms or cancels a single failure. The caller validates
// project existence independently of network ownership or visibility.
func (s *Service) SetUnavailableList(projectID string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enabled {
		s.unavailableLists[projectID] = struct{}{}
	} else {
		delete(s.unavailableLists, projectID)
	}
}

// networkListMarkerLocked preserves the positive-limit-only marker contract.
// Its caller holds either the service read lock or write lock.
func (s *Service) networkListMarkerLocked(projectID string, all bool, options PageOptions) (*domain.Network, error) {
	if options.Limit <= 0 || options.Marker == "" {
		return nil, nil
	}
	network, exists := s.networks[options.Marker]
	if !exists || !(all || s.visibleNetwork(network, projectID)) {
		return nil, ErrNetworkNotFound
	}
	return &network, nil
}
