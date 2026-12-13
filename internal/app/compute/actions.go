package compute

import (
	"cmp"
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrActionNotFound = errors.New("compute server action not found")

// ActionRequest identifies the caller and API request that starts a server action.
type ActionRequest struct {
	ProjectID      string
	UserID         string
	RequestID      string
	ActorProjectID string
	Admin          bool
}

func (r ActionRequest) flavorAccess() FlavorAccess {
	return FlavorAccess{ProjectID: r.actorProject(), Admin: r.Admin}
}

func (r ActionRequest) actorProject() string {
	return cmp.Or(r.ActorProjectID, r.ProjectID)
}

// ListActions returns the server's action records from newest to oldest.
func (s *Service) ListActions(projectID, serverID string) ([]domain.Action, error) {
	return s.listActions(projectID, serverID, false)
}

// ListActionsWithDeleted also reads the action records of a deleted server.
func (s *Service) ListActionsWithDeleted(projectID, serverID string) ([]domain.Action, error) {
	return s.listActions(projectID, serverID, true)
}

// GetAction returns the newest action record started by the request.
func (s *Service) GetAction(projectID, serverID, requestID string) (domain.Action, error) {
	return s.getAction(projectID, serverID, requestID, false)
}

// GetActionWithDeleted also reads the action records of a deleted server.
func (s *Service) GetActionWithDeleted(projectID, serverID, requestID string) (domain.Action, error) {
	return s.getAction(projectID, serverID, requestID, true)
}

func (s *Service) listActions(projectID, serverID string, readDeleted bool) ([]domain.Action, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.actionRecord(projectID, serverID, readDeleted)
	if !ok {
		return nil, ErrServerNotFound
	}
	actions := slices.Clone(record.actions)
	slices.Reverse(actions)
	return actions, nil
}

func (s *Service) getAction(projectID, serverID, requestID string, readDeleted bool) (domain.Action, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.actionRecord(projectID, serverID, readDeleted)
	if !ok {
		return domain.Action{}, ErrServerNotFound
	}
	for _, action := range slices.Backward(record.actions) {
		if action.RequestID == requestID {
			return action, nil
		}
	}
	return domain.Action{}, ErrActionNotFound
}

func (s *Service) actionRecord(projectID, serverID string, readDeleted bool) (*serverRecord, bool) {
	if record, ok := s.find(projectID, serverID); ok || !readDeleted {
		return record, ok
	}
	record, ok := s.deleted[serverID]
	if !ok || record.server.ProjectID != projectID {
		return nil, false
	}
	return record, true
}

// recordAction appends a record with the compute lock already held.
func (s *Service) recordAction(record *serverRecord, request ActionRequest, name string) {
	record.actions = append(record.actions, domain.Action{
		Name:      name,
		ServerID:  record.server.ID,
		RequestID: request.RequestID,
		ProjectID: request.actorProject(),
		UserID:    request.UserID,
		StartTime: s.now().UTC(),
	})
}
