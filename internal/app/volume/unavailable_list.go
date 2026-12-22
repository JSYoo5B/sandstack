package volume

// GetListPage consumes one pending project failure after validating the marker.
// List and ListPage remain independent for internal volume lookups.
func (s *Service) GetListPage(projectID string, options PageOptions) (VolumePage, error) {
	s.mu.Lock()
	if _, err := s.listMarker(projectID, options.AllProjects, options.Marker); err != nil {
		s.mu.Unlock()
		return VolumePage{}, err
	}
	if !options.Filter.MatchNothing {
		if err := volumeSortColumns.check(options.Sort); err != nil {
			s.mu.Unlock()
			return VolumePage{}, err
		}
	}
	if _, pending := s.unavailableLists[projectID]; pending {
		delete(s.unavailableLists, projectID)
		s.mu.Unlock()
		return VolumePage{}, ErrListUnavailable
	}
	s.mu.Unlock()

	return s.ListPage(projectID, options)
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
