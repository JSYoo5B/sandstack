package volume

import "time"

// Message describes a failed asynchronous volume operation.
type Message struct {
	ID           string
	ProjectID    string
	RequestID    string
	ResourceType string
	ResourceUUID string
	ActionID     string
	DetailID     string
	CreatedAt    time.Time
	ExpiresAt    time.Time
}
