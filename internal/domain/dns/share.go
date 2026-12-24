package dns

import "time"

// Share lets another project read a zone and manage its own record sets in it.
type Share struct {
	ID              string
	ZoneID          string
	ProjectID       string
	TargetProjectID string
	CreatedAt       time.Time
	UpdatedAt       *time.Time
}
