package network

// Flavor offers the service profiles bound to it for one service type.
type Flavor struct {
	ID          string
	Name        string
	Description *string
	ServiceType string
	Enabled     bool
	ProfileIDs  []string
}

type ServiceProfile struct {
	ID          string
	Description *string
	Driver      string
	Metainfo    *string
	Enabled     bool
}

type ServiceProvider struct {
	ServiceType string
	Name        string
	Driver      string
	Default     bool
}
