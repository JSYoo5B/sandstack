package volume

import "time"

type Backup struct {
	ID               string
	ProjectID        string
	UserID           string
	VolumeID         string
	SnapshotID       string
	ParentID         string
	Name             NullableText
	Description      NullableText
	Container        NullableText
	Metadata         map[string]string
	Size             int
	ObjectCount      int
	State            State
	FailReason       string
	DependentBackups int
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DataTimestamp    time.Time
	RestoreVolumeID  string
	// PendingRestores lists the target volumes of unfinished restores, oldest
	// first. They outlive a status that an administrator writes meanwhile.
	PendingRestores  []string
	AvailabilityZone string
	Service          string
	Source           BackupSource
}

// BackupSource is the volume metadata a completed backup can restore.
type BackupSource struct {
	Name            NullableText
	Description     NullableText
	Metadata        map[string]string
	ImageMetadata   map[string]string
	TypeID          string
	EncryptionKeyID string
}

type Restore struct {
	BackupID   string
	VolumeID   string
	VolumeName NullableText
}
