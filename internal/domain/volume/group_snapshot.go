package volume

import "time"

// GroupSnapshot names one snapshot of each volume a group had.
type GroupSnapshot struct {
	ID          string
	ProjectID   string
	UserID      string
	GroupID     string
	GroupTypeID string
	Name        NullableText
	Description NullableText
	State       State
	CreatedAt   time.Time
}
