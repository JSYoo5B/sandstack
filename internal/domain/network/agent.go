package network

import "time"

const (
	AgentTypeDHCP       = "DHCP agent"
	AgentTypeOVNGateway = "OVN Controller Gateway agent"
)

type Agent struct {
	ID               string
	Type             string
	Binary           string
	Topic            string
	Host             string
	AvailabilityZone string
	AdminDown        bool
	Description      *string
	Configurations   map[string]any
	CreatedAt        time.Time
	StartedAt        time.Time
	HeartbeatAt      time.Time
}
