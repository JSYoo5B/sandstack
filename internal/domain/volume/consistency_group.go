package volume

import "time"

// ConsistencyGroup is a group of the reserved consistency group type.
// An unscheduled group was never placed on a backend.
type ConsistencyGroup struct {
	ID               string
	ProjectID        string
	Name             NullableText
	Description      NullableText
	State            State
	AvailabilityZone string
	VolumeTypeIDs    []string
	CreatedAt        time.Time
	Scheduled        bool
}
