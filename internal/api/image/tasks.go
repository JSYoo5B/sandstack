package image

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	tasksGoneMessage = "The Tasks API is no longer available. Use the interoperable image import API " +
		"and GET /v2/images/{image_id}/tasks instead."
	taskTimeLayout = "2006-01-02T15:04:05.000000"
)

func registerGoneTasks(router chi.Router, h handler) {
	gone := h.withProject(writeTasksGone)
	goneWithoutBody := h.withProject(rejectBody(writeTasksGone))
	router.Get(Path+"/schemas/task", goneWithoutBody)
	router.Get(Path+"/schemas/tasks", goneWithoutBody)
	router.Get(Path+"/tasks", goneWithoutBody)
	router.Post(Path+"/tasks", gone)
	router.Get(Path+"/tasks/{taskID}", goneWithoutBody)
	router.Delete(Path+"/tasks/{taskID}", goneWithoutBody)
}

func rejectBody(
	next func(http.ResponseWriter, *http.Request, app.Caller),
) func(http.ResponseWriter, *http.Request, app.Caller) {
	return func(w http.ResponseWriter, r *http.Request, caller app.Caller) {
		if r.ContentLength != 0 {
			writeError(w, r, "A body is not expected with this request.", http.StatusBadRequest)
			return
		}
		next(w, r, caller)
	}
}

func writeTasksGone(w http.ResponseWriter, r *http.Request, _ app.Caller) {
	writeError(w, r, tasksGoneMessage, http.StatusGone)
}

type imageTaskBody struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	Status    string            `json:"status"`
	Owner     string            `json:"owner"`
	ExpiresAt string            `json:"expires_at"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
	DeletedAt *string           `json:"deleted_at"`
	Deleted   bool              `json:"deleted"`
	ImageID   string            `json:"image_id"`
	RequestID string            `json:"request_id"`
	UserID    string            `json:"user_id"`
	Input     imageTaskInput    `json:"input"`
	Result    map[string]string `json:"result"`
	Message   *string           `json:"message"`
}

type imageTaskInput struct {
	ImageID   string         `json:"image_id"`
	ImportReq map[string]any `json:"import_req"`
	Backend   []*string      `json:"backend"`
}

func (h handler) listImageTasks(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	tasks, err := h.service.ImageTasks(caller, pathParam(r, "imageID"))
	switch {
	case errors.Is(err, app.ErrImageNotFound), errors.Is(err, app.ErrImageConcealed):
		writeError(w, r, "The resource could not be found.", http.StatusNotFound)
		return
	case err != nil:
		writeError(w, r, "Unable to list the image tasks.", http.StatusInternalServerError)
		return
	}
	bodies := make([]imageTaskBody, 0, len(tasks))
	for _, task := range tasks {
		bodies = append(bodies, newImageTaskBody(task))
	}
	writeJSON(w, http.StatusOK, struct {
		Tasks []imageTaskBody `json:"tasks"`
	}{Tasks: bodies})
}

func newImageTaskBody(task domain.ImportTask) imageTaskBody {
	body := imageTaskBody{
		ID:        task.ID,
		Type:      domain.TaskTypeImageImport,
		Status:    task.Status,
		Owner:     task.Owner,
		ExpiresAt: formatTaskTime(task.ExpiresAt),
		CreatedAt: formatTaskTime(task.CreatedAt),
		UpdatedAt: formatTaskTime(task.UpdatedAt),
		ImageID:   task.ImageID,
		RequestID: task.RequestID,
		UserID:    task.UserID,
		Input: imageTaskInput{
			ImageID:   task.ImageID,
			ImportReq: task.Request,
			Backend:   []*string{nil},
		},
	}
	if task.Status == domain.TaskStatusFailure {
		body.Message = &task.Message
	} else {
		body.Result = map[string]string{"image_id": task.ImageID}
	}
	return body
}

func formatTaskTime(value time.Time) string {
	return value.UTC().Format(taskTimeLayout)
}
