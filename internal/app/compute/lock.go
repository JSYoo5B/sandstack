package compute

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrServerLocked = errors.New("the server is locked")

const (
	LockedByOwner = "owner"
	LockedByAdmin = "admin"
)

func (s *Service) Lock(request ActionRequest, serverID string) error {
	return s.LockWithReason(request, serverID, "")
}

func (s *Service) LockWithReason(request ActionRequest, serverID, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	owner := request.actorProject() == record.server.ProjectID
	if record.server.Locked && owner {
		return nil
	}
	record.server.Locked = true
	if reason != "" {
		record.server.LockedReason = reason
	}
	record.server.LockedBy = LockedByAdmin
	if owner {
		record.server.LockedBy = LockedByOwner
	}
	record.server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, domain.ActionLock)
	return nil
}

func (s *Service) Unlock(request ActionRequest, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	record.server.Locked = false
	record.server.LockedBy = ""
	record.server.LockedReason = ""
	record.server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, domain.ActionUnlock)
	return nil
}

func (r ActionRequest) checkLock(server domain.Server) error {
	if server.Locked && !r.Admin {
		return &LockedError{ServerID: server.ID}
	}
	return nil
}
