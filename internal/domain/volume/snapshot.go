package volume

import "time"

type Snapshot struct {
	ID        string
	ProjectID string
	UserID    string
	VolumeID  string
	// GroupSnapshotID is set on a snapshot taken with its group.
	GroupSnapshotID string
	Name            NullableText
	Description     NullableText
	Size            int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	State           State
	Progress        string
	Metadata        map[string]string
	ImageMetadata   map[string]string
	// Unscheduled marks a snapshot that the scheduler never placed on the backend.
	Unscheduled  bool
	Managed      bool
	ManageSource string
}
