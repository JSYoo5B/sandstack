package image

import "github.com/JSYoo5B/sandstack/internal/app/policy"

// GetListPage consumes one pending project failure after validating the marker.
// List and ListPage remain independent for internal image lookups.
func (s *Service) GetListPage(caller Caller, options PageOptions) (ImagePage, error) {
	access := authorize(caller)
	if err := access.enforceList(); err != nil {
		return ImagePage{}, err
	}
	projectID := access.projectID
	s.mu.Lock()
	if _, err := s.listMarker(access.viewer(), options.Marker); err != nil {
		s.mu.Unlock()
		return ImagePage{}, err
	}
	if _, pending := s.unavailableLists[projectID]; pending {
		delete(s.unavailableLists, projectID)
		s.mu.Unlock()
		return ImagePage{}, ErrListUnavailable
	}
	s.mu.Unlock()

	return s.listPage(access.viewer(), options)
}

// AuthorizeList applies the list policy to a request that ends before listing.
func (s *Service) AuthorizeList(caller Caller) error {
	return authorize(caller).enforceList()
}

func (a access) enforceList() error {
	return a.enforce("get_images", policy.Target{"project_id": a.projectID})
}

// SetUnavailableList arms or cancels one list failure for a requesting project.
// The caller validates the project's existence independently of image ownership.
func (s *Service) SetUnavailableList(projectID string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if enabled {
		s.unavailableLists[projectID] = struct{}{}
	} else {
		delete(s.unavailableLists, projectID)
	}
}
