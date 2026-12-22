package volume

import "time"

type AttachStatus string

const (
	AttachStatusReserved  AttachStatus = "reserved"
	AttachStatusAttaching AttachStatus = "attaching"
	AttachStatusAttached  AttachStatus = "attached"

	AttachStatusErrorAttaching AttachStatus = "error_attaching"
)

type Attachment struct {
	ID             string
	MappingID      string
	VolumeID       string
	ServerID       string
	HostName       string
	Device         string
	Mode           string
	Legacy         bool
	Managed        bool
	Status         AttachStatus
	ConnectionInfo map[string]any
	CreatedAt      time.Time
	UpdatedAt      time.Time
	AttachedAt     time.Time
}
