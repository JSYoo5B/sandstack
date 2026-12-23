package compute

import (
	"errors"
	"maps"
)

var ErrServerMetadatumNotFound = errors.New("server metadata key not found")

// GetMetadatum reads one live metadata item independently of detail faults.
func (s *Service) GetMetadatum(projectID, serverID, key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.find(projectID, serverID)
	if !ok {
		return "", ErrServerNotFound
	}
	value, found := record.server.Metadata[key]
	if !found {
		return "", ErrServerMetadatumNotFound
	}
	return value, nil
}

// PutMetadatum adds or replaces one item under the collection write rules.
func (s *Service) PutMetadatum(request ActionRequest, serverID, key, value string) error {
	_, err := s.MergeMetadata(request, serverID, map[string]string{key: value})
	return err
}

// DeleteMetadatum removes one item while preserving the server timestamp.
func (s *Service) DeleteMetadatum(request ActionRequest, serverID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if _, found := server.Metadata[key]; !found {
		return ErrServerMetadatumNotFound
	}
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkServerState(ErrServerMetadataState, "delete metadata", *server, metadataWriteStates); err != nil {
		return err
	}
	metadata := maps.Clone(server.Metadata)
	delete(metadata, key)
	server.Metadata = metadata
	return nil
}
