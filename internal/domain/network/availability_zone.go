package network

const AgentAvailabilityZone = "nova"

const (
	AvailabilityZoneResourceNetwork = "network"
	AvailabilityZoneResourceRouter  = "router"
	AvailabilityZoneAvailable       = "available"
	AvailabilityZoneUnavailable     = "unavailable"
)

type AvailabilityZone struct {
	Name     string
	Resource string
	State    string
}
