package image

// GetListPage consumes one pending project failure after validating the marker.
// List and ListPage remain independent for internal image lookups.
func (s *Service) GetListPage(projectID string, filter ListFilter, marker *string, limit int) (ImagePage, error) {
	s.mu.Lock()
	if _, err := s.listMarker(projectID, marker); err != nil {
		s.mu.Unlock()
		return ImagePage{}, err
	}
	if _, pending := s.unavailableLists[projectID]; pending {
		delete(s.unavailableLists, projectID)
		s.mu.Unlock()
		return ImagePage{}, ErrListUnavailable
	}
	s.mu.Unlock()

	return s.ListPage(projectID, filter, marker, limit)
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
