package volume

// GetListPage consumes one pending project failure after validating the marker.
// List and ListPage remain independent for internal volume lookups.
func (s *Service) GetListPage(projectID string, filter ListFilter, marker *string, limit int) (VolumePage, error) {
	s.mu.Lock()
	if _, err := s.listMarker(projectID, marker); err != nil {
		s.mu.Unlock()
		return VolumePage{}, err
	}
	if _, pending := s.unavailableLists[projectID]; pending {
		delete(s.unavailableLists, projectID)
		s.mu.Unlock()
		return VolumePage{}, ErrListUnavailable
	}
	s.mu.Unlock()

	return s.ListPage(projectID, filter, marker, limit)
}

// SetUnavailableList arms or cancels one list failure for a requesting project.
// The caller validates the project's existence independently of volume ownership.
func (s *Service) SetUnavailableList(projectID string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if enabled {
		s.unavailableLists[projectID] = struct{}{}
	} else {
		delete(s.unavailableLists, projectID)
	}
}
