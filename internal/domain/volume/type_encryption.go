package volume

import "time"

type TypeEncryption struct {
	ID              string
	VolumeTypeID    string
	Provider        string
	ControlLocation string
	Cipher          *string
	KeySize         *int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
