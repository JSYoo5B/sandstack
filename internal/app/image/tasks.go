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
		if task.ImageID != imageID || !access.admin && task.Owner != projectID || expired(task, now) {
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

// expired reports whether a finished task outlived its time to live.
func expired(task domain.ImportTask, now time.Time) bool {
	return !task.ExpiresAt.IsZero() && now.After(task.ExpiresAt)
}

// startImportTask runs with the lock held and returns the ID of the processing task.
func (s *Service) startImportTask(projectID, imageID string, caller ImportCaller) string {
	started := s.now().UTC().Truncate(time.Second)
	task := domain.ImportTask{
		ID:        s.newID(),
		Status:    domain.TaskStatusProcessing,
		Owner:     projectID,
		ImageID:   imageID,
		UserID:    caller.UserID,
		RequestID: caller.RequestID,
		Request:   maps.Clone(caller.Request),
		CreatedAt: started,
		UpdatedAt: started,
	}
	maps.DeleteFunc(s.tasks, func(_ string, stored domain.ImportTask) bool {
		return expired(stored, started)
	})
	s.tasks[task.ID] = task
	return task.ID
}

// finishImportTask runs with the lock held. A task gets its expiry only when it ends.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/domain/__init__.py#L440-L450
func (s *Service) finishImportTask(taskID string, failed bool) {
	finished := s.now().UTC().Truncate(time.Second)
	task := s.tasks[taskID]
	task.Status = domain.TaskStatusSuccess
	if failed {
		task.Status = domain.TaskStatusFailure
		task.Message = ImportTaskFailureMessage
	}
	task.UpdatedAt = finished
	task.ExpiresAt = finished.Add(TaskTimeToLive)
	s.tasks[taskID] = task
}
