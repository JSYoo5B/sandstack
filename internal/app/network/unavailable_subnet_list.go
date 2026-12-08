package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrSubnetListUnavailable = errors.New("subnet list is temporarily unavailable")

// GetSubnetListPage consumes one requesting-project failure. Subnet lists ignore
// missing or invisible markers, so these requests also consume the pending fault.
// The pure reader remains the single source of marker and visibility rules.
func (s *Service) GetSubnetListPage(
	projectID string, filter SubnetListFilter, options SubnetPageOptions,
) (Page[domain.Subnet], error) {
	s.mu.Lock()
	if _, pending := s.unavailableSubnetLists[projectID]; pending {
		delete(s.unavailableSubnetLists, projectID)
		s.mu.Unlock()
		return Page[domain.Subnet]{}, ErrSubnetListUnavailable
	}
	s.mu.Unlock()

	return s.ListSubnetsPage(projectID, filter, options), nil
}

// SetSubnetListUnavailable arms or cancels one failure. The caller validates
// project existence, independently of subnet ownership and visibility.
func (s *Service) SetSubnetListUnavailable(projectID string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enabled {
		s.unavailableSubnetLists[projectID] = struct{}{}
	} else {
		delete(s.unavailableSubnetLists, projectID)
	}
}
