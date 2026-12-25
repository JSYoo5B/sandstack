package volume

import (
	"maps"
	"strconv"
	"time"
)

type State string

const (
	StateAvailable        State = "available"
	StateCreating         State = "creating"
	StateManaging         State = "managing"
	StateErrorManaging    State = "error_managing"
	StateError            State = "error"
	StateInUse            State = "in-use"
	StateAttaching        State = "attaching"
	StateDetaching        State = "detaching"
	StateReserved         State = "reserved"
	StateExtending        State = "extending"
	StateErrorExtending   State = "error_extending"
	StateBackingUp        State = "backing-up"
	StateRestoring        State = "restoring"
	StateRestoringBackup  State = "restoring-backup"
	StateErrorRestoring   State = "error_restoring"
	StateDeleting         State = "deleting"
	StateErrorDeleting    State = "error_deleting"
	StateAwaitingTransfer State = "awaiting-transfer"
	StateReverting        State = "reverting"
	StateDownloading      State = "downloading"
	StateMaintenance      State = "maintenance"
	StateRetyping         State = "retyping"
)

type Volume struct {
	ID                   string
	Name                 NullableText
	Description          NullableText
	ProjectID            string
	UserID               string
	SnapshotID           string
	SourceVolumeID       string
	GroupID              string
	Size                 int
	TypeID               string
	EncryptionKeyID      string
	CreatedAt            time.Time
	UpdatedAt            time.Time
	State                State
	PreviousState        State
	MigrationStatus      string
	Attachments          []Attachment
	Multiattach          bool
	Metadata             map[string]string
	AdminMetadata        map[string]string
	ImageMetadata        map[string]string
	PendingImageMetadata map[string]string
	Bootable             bool
	BootableOnProvision  bool
	// Unscheduled marks a volume that no backend accepted, so it has no host.
	Unscheduled  bool
	ManageSource string
	// ManagedZone is the zone a manage request named. Any other volume is in the backend's zone.
	ManagedZone NullableText
}

// ImageSource is the Glance image metadata captured for volume provisioning.
type ImageSource struct {
	ID              string
	Name            string
	Checksum        string
	ContainerFormat string
	DiskFormat      string
	Size            int64
	MinDiskGiB      int
	MinRAMMiB       int
	Properties      map[string]string
}

// Metadata renders the image as the volume image metadata Cinder stores.
func (source ImageSource) Metadata() map[string]string {
	if source.ID == "" {
		return nil
	}
	metadata := maps.Clone(source.Properties)
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadata["image_id"] = source.ID
	metadata["size"] = strconv.FormatInt(source.Size, 10)
	metadata["min_disk"] = strconv.Itoa(source.MinDiskGiB)
	metadata["min_ram"] = strconv.Itoa(source.MinRAMMiB)
	for key, value := range map[string]string{
		"image_name":       source.Name,
		"container_format": source.ContainerFormat,
		"disk_format":      source.DiskFormat,
		"checksum":         source.Checksum,
	} {
		if value != "" {
			metadata[key] = value
		}
	}
	return metadata
}

// NullableText distinguishes a stored empty string from an unset field.
type NullableText struct {
	Value string
	Valid bool
}
