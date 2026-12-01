package network

// SetStaleDetail freezes detail reads at the current live network state.
// Repeating an enable keeps the original snapshot until the control is cleared.
func (s *Service) SetStaleDetail(networkID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	network, exists := s.networks[networkID]
	if !exists {
		return ErrNetworkNotFound
	}
	if !enabled {
		delete(s.staleDetails, networkID)
		return nil
	}
	if _, captured := s.staleDetails[networkID]; !captured {
		s.staleDetails[networkID] = snapshot(network)
	}
	return nil
}
