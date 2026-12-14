package volume

type VolumeType struct {
	ID          string
	Name        string
	Description *string
	Public      bool
	ExtraSpecs  map[string]NullableText
}

type ProjectDefaultType struct {
	ProjectID    string
	VolumeTypeID string
}
