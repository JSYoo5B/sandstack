package image

import "time"

const (
	TaskTypeImageImport  = "api_image_import"
	TaskStatusProcessing = "processing"
	TaskStatusSuccess    = "success"
	TaskStatusFailure    = "failure"
)

type ImportTask struct {
	ID        string
	Status    string
	Owner     string
	ImageID   string
	UserID    string
	RequestID string
	Request   map[string]any
	Message   string
	CreatedAt time.Time
	UpdatedAt time.Time
	// ExpiresAt is zero until the task ends.
	ExpiresAt time.Time
}
