package compute

import "time"

type Status string

const (
	StatusBuild            Status = "build"
	StatusActive           Status = "active"
	StatusError            Status = "error"
	StatusShutoff          Status = "shutoff"
	StatusPaused           Status = "paused"
	StatusSuspended        Status = "suspended"
	StatusResized          Status = "verify_resize"
	StatusShelved          Status = "shelved"
	StatusShelvedOffloaded Status = "shelved_offloaded"
	StatusRescued          Status = "rescue"
)

const TaskImageSnapshotPending = "image_snapshot_pending"

type Server struct {
	ID               string
	Name             string
	Description      *string
	Hostname         string
	UserData         *string
	ProjectID        string
	UserID           string
	ImageID          string
	FlavorID         string
	KeyName          string
	AutoDiskConfig   bool
	CreatedAt        time.Time
	UpdatedAt        time.Time
	LaunchedAt       time.Time
	State            Status
	Locked           bool
	LockedBy         string
	Fault            *Fault
	Metadata         map[string]string
	Tags             []string
	Ports            []ServerPort
	BootVolume       *BootVolume
	ImageMeta        *ImageMeta
	TaskState        string
	PendingImageID   string
	Resize           *ResizeOrigin
	Placed           bool
	AvailabilityZone string
	ShelvedImageID   string
}

// ResizeOrigin is the flavor and state a resized server returns to on revert.
type ResizeOrigin struct {
	FlavorID string
	State    Status
}

type ImageMeta struct {
	MinRAMMiB       int
	MinDiskGiB      int
	ContainerFormat string
	DiskFormat      string
	Properties      map[string]string
}

type BootVolume struct {
	VolumeID            string
	ImageID             string
	Size                int
	DeleteOnTermination bool
}

// ServerPort is a Neutron port bound to the server. Nova unbinds preserved
// ports on deletion and deletes the ports it created.
type ServerPort struct {
	ID       string
	Preserve bool
}

func (s Server) Status() Status {
	if s.Fault != nil {
		return StatusError
	}
	if s.State == "" {
		return StatusActive
	}
	return s.State
}

type Fault struct {
	Code      int
	Message   string
	CreatedAt time.Time
}
