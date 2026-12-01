package volume

// SetStaleDetail freezes detail reads at the current live volume state.
// Repeating an enable keeps the original snapshot until the control is cleared.
func (s *Service) SetStaleDetail(volumeID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, exists := s.volumes[volumeID]
	if !exists {
		return ErrVolumeNotFound
	}
	if !enabled {
		delete(s.staleDetails, volumeID)
		return nil
	}
	if _, captured := s.staleDetails[volumeID]; !captured {
		s.staleDetails[volumeID] = cloneVolume(volume)
	}
	return nil
}
