package volume

import "time"

// Group is a generic volume group. Consistency groups are groups of the type
// reserved for them. An unscheduled group was never placed on a backend.
type Group struct {
	ID               string
	ProjectID        string
	UserID           string
	Name             NullableText
	Description      NullableText
	State            State
	AvailabilityZone string
	GroupTypeID      string
	VolumeTypeIDs    []string
	GroupSnapshotID  string
	SourceGroupID    string
	CreatedAt        time.Time
	Scheduled        bool
}
