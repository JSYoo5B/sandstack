package compute

import "time"

const AggregateZoneKey = "availability_zone"

type Aggregate struct {
	ID        int
	UUID      string
	Name      string
	Hosts     []string
	Metadata  map[string]string
	CreatedAt time.Time
	UpdatedAt *time.Time
}
