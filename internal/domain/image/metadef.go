package image

import "time"

type MetadefNamespace struct {
	ID          int
	Namespace   string
	DisplayName *string
	Description *string
	Visibility  string
	Protected   bool
	Owner       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
