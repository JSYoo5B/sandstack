package dns

import "time"

// Task is an import of a zone file or an export to one.
type Task struct {
	ID        string
	ProjectID string
	ZoneID    *string
	Status    Status
	Message   *string
	// Location is where a finished export can be read.
	Location  *string
	Version   int
	CreatedAt time.Time
	UpdatedAt *time.Time
}
