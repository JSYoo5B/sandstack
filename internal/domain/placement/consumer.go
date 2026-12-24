package placement

import "time"

// Consumer owns allocations. An empty Type means that no request named one.
type Consumer struct {
	UUID       string
	Generation int
	ProjectID  string
	UserID     string
	Type       string
}

// Allocation is the amount of one resource class that a consumer holds on a
// provider.
type Allocation struct {
	ProviderUUID       string
	ProviderGeneration int
	Consumer           Consumer
	ResourceClass      string
	Used               int
	CreatedAt          time.Time
}
