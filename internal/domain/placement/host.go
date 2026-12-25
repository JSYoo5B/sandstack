package placement

import "slices"

// Host is a provider as the service that runs it reports it.
type Host struct {
	UUID        string
	Name        string
	Inventories []Inventory
	Traits      []string
	Aggregates  []string
	// Revision tells apart the states of the service that reports the host.
	Revision uint64
}

// Claim is what a consumer holds on a host.
type Claim struct {
	ConsumerUUID string
	ProjectID    string
	UserID       string
	Type         string
	Resources    []ClaimedResource
}

// Equal tells whether two claims hold the same for the same consumer.
func (c Claim) Equal(other Claim) bool {
	return c.ConsumerUUID == other.ConsumerUUID && c.ProjectID == other.ProjectID && c.UserID == other.UserID &&
		c.Type == other.Type && slices.Equal(c.Resources, other.Resources)
}

// ClaimedResource is an amount of one resource class.
type ClaimedResource struct {
	Class  string
	Amount int
}
