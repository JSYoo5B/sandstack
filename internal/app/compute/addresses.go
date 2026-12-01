package compute

// Addresses reads live network addresses without consuming server detail faults.
// Unlike the server detail view, standalone addresses remain visible during BUILD.
func (s *Servers) Addresses(projectID, serverID string) ([]ServerNetwork, error) {
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	detail := s.describeNetworks(ServerDetail{Server: record.server}, false)
	return detail.Networks, nil
}
