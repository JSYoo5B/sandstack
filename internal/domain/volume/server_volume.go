package volume

// ServerVolumeSource is the volume Compute creates for a block device.
type ServerVolumeSource struct {
	Name       string
	ImageID    string
	SnapshotID string
	Size       int
	VolumeType string
	Admin      bool
}
