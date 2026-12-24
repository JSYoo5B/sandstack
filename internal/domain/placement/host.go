package placement

// Host is a provider as the service that runs it reports it.
type Host struct {
	UUID        string
	Name        string
	Inventories []Inventory
	Traits      []string
	Aggregates  []string
}

// Claim is what a consumer holds on a host.
type Claim struct {
	ConsumerUUID string
	ProjectID    string
	UserID       string
	Type         string
	Resources    []ClaimedResource
}

// ClaimedResource is an amount of one resource class.
type ClaimedResource struct {
	Class  string
	Amount int
}
