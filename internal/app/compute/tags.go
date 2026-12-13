package compute

import (
	"errors"
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrTagNotFound = errors.New("compute server tag not found")
	ErrInvalidTag  = errors.New("compute server tag is invalid")
	ErrTagLimit    = fmt.Errorf("The number of tags exceeded the per-server limit %d", domain.MaxServerTags)
)

var taggableStates = []domain.Status{
	domain.StatusActive, domain.StatusPaused, domain.StatusSuspended, domain.StatusShutoff,
}

// Tags returns the server's tags in ascending order.
func (s *Service) Tags(projectID, serverID string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	return slices.Clone(record.server.Tags), nil
}

func (s *Service) HasTag(projectID, serverID, tag string) (bool, error) {
	tags, err := s.Tags(projectID, serverID)
	return slices.Contains(tags, tag), err
}

// AddTag adds one tag and reports whether the server did not have it.
func (s *Service) AddTag(projectID, serverID, tag string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.taggableRecord(projectID, serverID, "update tag")
	if err != nil {
		return false, err
	}
	if !domain.ValidTag(tag) {
		return false, ErrInvalidTag
	}
	server := &record.server
	if len(server.Tags) >= domain.MaxServerTags {
		return false, ErrTagLimit
	}
	index, found := slices.BinarySearch(server.Tags, tag)
	if found {
		return false, nil
	}
	server.Tags = slices.Insert(server.Tags, index, tag)
	return true, nil
}

// ReplaceTags sets the server's tags to the distinct requested tags.
func (s *Service) ReplaceTags(projectID, serverID string, tags []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.taggableRecord(projectID, serverID, "update tags")
	if err != nil {
		return nil, err
	}
	replaced := distinctTags(tags)
	record.server.Tags = replaced
	return slices.Clone(replaced), nil
}

func (s *Service) DeleteTag(projectID, serverID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.taggableRecord(projectID, serverID, "delete tag")
	if err != nil {
		return err
	}
	index, found := slices.BinarySearch(record.server.Tags, tag)
	if !found {
		return ErrTagNotFound
	}
	record.server.Tags = slices.Delete(record.server.Tags, index, index+1)
	return nil
}

func (s *Service) DeleteTags(projectID, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.taggableRecord(projectID, serverID, "delete tags")
	if err != nil {
		return err
	}
	record.server.Tags = nil
	return nil
}

func (s *Service) taggableRecord(projectID, serverID, method string) (*serverRecord, error) {
	record, ok := s.find(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	if status := record.server.Status(); !slices.Contains(taggableStates, status) {
		return nil, &InvalidStateError{Message: fmt.Sprintf(
			"Cannot '%s' instance %s while it is in vm_state %s", method, serverID, vmState(status))}
	}
	return record, nil
}

func distinctTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(tags)))
}
