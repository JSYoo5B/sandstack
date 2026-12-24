package baremetal

import "time"

// Volume is a volume connector or a volume target of a node. The fields that
// the two do not share are in Attributes under the names of the API.
type Volume struct {
	ID        int
	UUID      string
	NodeUUID  string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Attributes map[string]any
}

// Clone copies the volume so that a caller cannot change the stored one.
func (v *Volume) Clone() Volume {
	copied := *v
	copied.Attributes = CloneDocument(v.Attributes)
	return copied
}
