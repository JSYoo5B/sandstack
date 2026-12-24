package volume

import "time"

type VolumeType struct {
	ID          string
	Name        string
	Description *string
	Public      bool
	ExtraSpecs  map[string]NullableText
	QoSSpecsID  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type ProjectDefaultType struct {
	ProjectID    string
	VolumeTypeID string
}
