package volume

import app "github.com/JSYoo5B/sandstack/internal/app/volume"

type volumeGroupFields struct {
	GroupID *string `json:"group_id"`
}

func describeVolumeGroup(version Version) *volumeGroupFields {
	if !version.AtLeast(3, 13) {
		return nil
	}
	return &volumeGroupFields{}
}

type volumeServiceFields struct {
	SharedTargets bool   `json:"shared_targets"`
	ServiceUUID   string `json:"service_uuid"`
}

func describeVolumeService(version Version) *volumeServiceFields {
	if !version.AtLeast(3, 48) {
		return nil
	}
	return &volumeServiceFields{ServiceUUID: app.VolumeServiceUUID}
}
