package dns

import "time"

// FloatingIP identifies an address of the Networking service.
type FloatingIP struct {
	ID      string
	Region  string
	Address string
}

// Key is the ID of the floating IP in the DNS API.
func (f FloatingIP) Key() string { return f.Region + ":" + f.ID }

// FloatingIPOwner marks a managed record as the PTR record of a floating IP.
type FloatingIPOwner struct {
	FloatingIP
	// ProjectID is the project that set the record.
	ProjectID   string
	Description *string
	CreatedAt   time.Time
}

// FloatingIPName is the name a PTR record gives a floating IP.
type FloatingIPName struct {
	FloatingIP
	Name        string
	Description *string
	TTL         int64
	Status      Status
	Action      Action
}
