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
	StatusSoftDeleted      Status = "soft_deleted"
	StatusDeleted          Status = "deleted"
)

const (
	TaskImageSnapshotPending = "image_snapshot_pending"
	TaskImageSnapshot        = "image_snapshot"
	TaskImageBackup          = "image_backup"
)

const (
	PowerNoState  = 0
	PowerRunning  = 1
	PowerPaused   = 3
	PowerShutdown = 4
)

type Server struct {
	ID               string
	InstanceSequence int
	Name             string
	Description      *string
	Hostname         string
	ReservationID    string
	LaunchIndex      int
	ConfigDrive      bool
	AccessIPv4       string
	AccessIPv6       string
	UserData         *string
	ProjectID        string
	UserID           string
	ImageID          string
	FlavorID         string
	Flavor           InstanceFlavor
	KeyName          string
	AutoDiskConfig   bool
	CreatedAt        time.Time
	UpdatedAt        time.Time
	LaunchedAt       time.Time
	TerminatedAt     time.Time
	State            Status
	PowerState       int
	Locked           bool
	LockedBy         string
	LockedReason     string
	Fault            *Fault
	PastFault        *Fault
	Metadata         map[string]string
	Tags             []string
	Ports            []ServerPort
	BootVolume       *VolumeMapping
	AttachedVolumes  []AttachedVolume
	PendingVolumes   []VolumeMapping
	LocalDisks       []LocalDisk
	RootDeviceName   string
	ImageMeta        *ImageMeta
	BootOwner        BootOwner
	TaskState        string
	PendingImageID   string
	Resize           *ResizeOrigin
	Placed           bool
	AvailabilityZone string
	RequestedZone    string
	ShelvedImageID   string
	TrustedCerts     []string
	SchedulerHints   map[string][]string
}

// BootOwner names the user, project, and comma-separated roles of the token
// that created a server.
type BootOwner struct {
	UserName    string
	ProjectName string
	Roles       string
}

// ResizeOrigin is the flavor and state a resized server returns to on revert.
type ResizeOrigin struct {
	FlavorID string
	Flavor   InstanceFlavor
	State    Status
}

// InstanceFlavor is the copy of a flavor and its extra specs that a server
// keeps from creation or resize.
type InstanceFlavor struct {
	Flavor
	InternalID int
	ExtraSpecs map[string]string
}

type ImageMeta struct {
	// Name is nil for the metadata of a boot volume.
	Name            *string
	MinRAMMiB       int
	MinDiskGiB      int
	ContainerFormat string
	DiskFormat      string
	Properties      map[string]string
}

// DeviceHints are the requested guest device attributes of a block device.
type DeviceHints struct {
	DiskBus     string
	DeviceType  string
	GuestFormat string
}

// VolumeMapping is a block device requested at boot. Without a volume, image,
// or snapshot ID it names a blank volume. Order is its place among all the
// volumes that the build connects.
type VolumeMapping struct {
	Order               int
	Device              string
	VolumeID            string
	ImageID             string
	SnapshotID          string
	Size                int
	DeleteOnTermination bool
	VolumeType          string
	Tag                 *string
	BootIndex           *int
	Hints               DeviceHints
	AnyImage            bool
	Unbuildable         bool
}

// LocalDisk is a swap or ephemeral disk on the host. Size is in MiB for swap
// and in GiB otherwise.
type LocalDisk struct {
	Size                int
	DeleteOnTermination bool
	BootIndex           *int
	Tag                 *string
	Hints               DeviceHints
	DeviceName          string
}

type AttachedVolume struct {
	Device              string
	VolumeID            string
	Tag                 *string
	DeleteOnTermination bool
	BootIndex           *int
	Hints               DeviceHints
}

// ServerPort is a Neutron port bound to the server. Nova unbinds preserved
// ports on deletion and deletes the ports it created.
type ServerPort struct {
	ID       string
	Preserve bool
	Tag      *string
}

func (s Server) Status() Status {
	if s.State == StatusDeleted {
		return StatusDeleted
	}
	if s.Fault != nil {
		return StatusError
	}
	if s.State == "" {
		return StatusActive
	}
	return s.State
}

func (s *Server) SetGuestState(status Status) {
	s.State, s.PowerState = status, guestPower(status)
}

func guestPower(status Status) int {
	switch status {
	case StatusActive, StatusRescued:
		return PowerRunning
	case StatusPaused:
		return PowerPaused
	case StatusShutoff, StatusSuspended, StatusShelved, StatusShelvedOffloaded, StatusSoftDeleted:
		return PowerShutdown
	}
	return PowerNoState
}

type Fault struct {
	Code      int
	Message   string
	CreatedAt time.Time
	Exception string
}

func (s *Server) ClearFault() {
	if s.Fault != nil {
		s.PastFault, s.Fault = s.LatestFault(), nil
	}
}

func (s Server) LatestFault() *Fault {
	if s.Fault == nil || (s.PastFault != nil && s.PastFault.CreatedAt.After(s.Fault.CreatedAt)) {
		return s.PastFault
	}
	return s.Fault
}

// RootDevice is the guest device of the server's root disk.
func (s Server) RootDevice() string {
	if s.RootDeviceName == "" {
		return "/dev/vda"
	}
	return s.RootDeviceName
}

const (
	ShareAttaching = "attaching"
	ShareDetaching = "detaching"
	ShareActive    = "active"
	ShareInactive  = "inactive"
	ShareError     = "error"
)

// ShareMapping is one share attached to a server.
type ShareMapping struct {
	UUID           string
	ShareID        string
	Status         string
	Tag            string
	ExportLocation string
	Protocol       string
}
