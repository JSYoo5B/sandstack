package volume

type volumeGroupFields struct {
	GroupID *string `json:"group_id"`
}

func describeVolumeGroup(version Version) *volumeGroupFields {
	if !version.AtLeast(3, 13) {
		return nil
	}
	return &volumeGroupFields{}
}
