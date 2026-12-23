package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrPortListUnavailable = errors.New("port list is temporarily unavailable")

// GetPortListPage consumes one requesting-project failure after validating the
// marker. Internal port queries remain independent of this client-facing fault.
func (s *Service) GetPortListPage(
	projectID string, filter PortListFilter, options PortPageOptions,
) (Page[domain.Port], error) {
	s.mu.Lock()
	if _, err := s.portListMarkerLocked(projectID, filter.AllProjects, options.PageOptions); err != nil {
		s.mu.Unlock()
		return Page[domain.Port]{}, err
	}
	if _, pending := s.unavailablePortLists[projectID]; pending {
		delete(s.unavailablePortLists, projectID)
		s.mu.Unlock()
		return Page[domain.Port]{}, ErrPortListUnavailable
	}
	s.mu.Unlock()

	return s.ListPortsPage(projectID, filter, options)
}

// SetPortListUnavailable arms or cancels one failure. Project existence is
// validated by the caller, independently of whether the project owns ports.
func (s *Service) SetPortListUnavailable(projectID string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enabled {
		s.unavailablePortLists[projectID] = struct{}{}
	} else {
		delete(s.unavailablePortLists, projectID)
	}
}

// portListMarkerLocked uses ownership unless all projects are listed, and only checks
// markers for positive limits. The caller holds the service read or write lock.
func (s *Service) portListMarkerLocked(projectID string, all bool, options PageOptions) (*domain.Port, error) {
	if options.Limit <= 0 || options.Marker == "" {
		return nil, nil
	}
	port, exists := s.ports[options.Marker]
	if !exists || !(all || s.portVisibleLocked(Caller{ProjectID: projectID}, port)) {
		return nil, ErrPortNotFound
	}
	return &port, nil
}
