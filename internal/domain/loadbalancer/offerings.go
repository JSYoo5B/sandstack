package loadbalancer

// NilID names the placeholder that Octavia's database keeps for deleted
// flavors and availability zones.
const NilID = "00000000-0000-0000-0000-000000000000"

// Offering is a flavor or an availability zone that load balancers can name.
// An availability zone has no ID of its own, so its ID is its name.
type Offering struct {
	ID          string
	Name        string
	Description string
	Enabled     bool
	ProfileID   string
}

// Profile holds the provider settings behind an offering as JSON text.
type Profile struct {
	ID       string
	Name     string
	Provider string
	Data     string
}
