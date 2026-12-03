package volume

import "time"

type Attachment struct {
	ID         string
	VolumeID   string
	ServerID   string
	HostName   string
	Device     string
	Mode       string
	Legacy     bool
	AttachedAt time.Time
}
