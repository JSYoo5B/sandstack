package compute

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrActionNotFound       = errors.New("compute server action not found")
	ErrActionMarkerNotFound = errors.New("compute server action marker not found")
)

// ActionPage selects a page of a newest-first action list. Since keeps
// actions updated at or after it, Before keeps actions updated at or before
// it, and Marker starts the page after the newest action of that request.
type ActionPage struct {
	Since  *time.Time
	Before *time.Time
	Marker *string
	Limit  int
}

// PageActions applies the page to actions listed from newest to oldest.
func PageActions(actions []domain.Action, page ActionPage) ([]domain.Action, error) {
	if page.Limit == 0 {
		return []domain.Action{}, nil
	}
	if page.Marker != nil {
		index := slices.IndexFunc(actions, func(action domain.Action) bool {
			return action.RequestID == *page.Marker
		})
		if index < 0 {
			return nil, ErrActionMarkerNotFound
		}
		actions = actions[index+1:]
	}
	selected := make([]domain.Action, 0, min(len(actions), page.Limit))
	for _, action := range actions {
		if len(selected) == page.Limit {
			break
		}
		updated := action.Updated().Truncate(time.Microsecond)
		if (page.Since == nil || !stored(updated).Before(*page.Since)) &&
			(page.Before == nil || !stored(updated).After(*page.Before)) {
			selected = append(selected, action)
		}
	}
	return selected, nil
}

// ActionRequest identifies the caller and API request that starts a server action.
type ActionRequest struct {
	ProjectID           string
	UserID              string
	RequestID           string
	ActorProjectID      string
	UserName            string
	ProjectName         string
	Roles               []string
	Admin               bool
	SupportsMultiattach bool
}

func (r ActionRequest) flavorAccess() FlavorAccess {
	return FlavorAccess{ProjectID: r.actorProject(), Admin: r.Admin}
}

func (r ActionRequest) bootOwner() domain.BootOwner {
	return domain.BootOwner{UserName: r.UserName, ProjectName: r.ProjectName, Roles: strings.Join(r.Roles, ",")}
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
		Events:    successEvents(record.server, name),
	})
}
