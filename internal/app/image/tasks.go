package image

import (
	"cmp"
	"maps"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// TaskTimeToLive is how long Glance keeps a finished task by default.
const TaskTimeToLive = 48 * time.Hour

// ImportCaller identifies the request that started an import task.
type ImportCaller struct {
	UserID    string
	RequestID string
	Request   map[string]any
}

// ImageTasks lists the unexpired tasks of a visible image that the caller may see.
func (s *Service) ImageTasks(caller Caller, imageID string) ([]domain.ImportTask, error) {
	access := authorize(caller)
	projectID := access.projectID
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, err := s.authorizedImage(access, "get_image", imageID); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	tasks := []domain.ImportTask{}
	for _, task := range s.tasks {
		if task.ImageID != imageID || !access.admin && task.Owner != projectID || now.After(task.ExpiresAt) {
			continue
		}
		task.Request = maps.Clone(task.Request)
		tasks = append(tasks, task)
	}
	slices.SortFunc(tasks, func(a, b domain.ImportTask) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return tasks, nil
}

// recordImportTask runs with the lock held.
func (s *Service) recordImportTask(projectID, imageID string, caller ImportCaller, failure string) {
	finished := s.now().UTC().Truncate(time.Second)
	status := domain.TaskStatusSuccess
	if failure != "" {
		status = domain.TaskStatusFailure
	}
	task := domain.ImportTask{
		ID:        s.newID(),
		Status:    status,
		Message:   failure,
		Owner:     projectID,
		ImageID:   imageID,
		UserID:    caller.UserID,
		RequestID: caller.RequestID,
		Request:   maps.Clone(caller.Request),
		CreatedAt: finished,
		UpdatedAt: finished,
		ExpiresAt: finished.Add(TaskTimeToLive),
	}
	maps.DeleteFunc(s.tasks, func(_ string, stored domain.ImportTask) bool {
		return finished.After(stored.ExpiresAt)
	})
	s.tasks[task.ID] = task
}
