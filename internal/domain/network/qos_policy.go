package network

type QoSPolicy struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Shared      bool
	Rules       []QoSBandwidthLimitRule
	StandardAttributes
}

type QoSBandwidthLimitRule struct {
	ID           string
	MaxKBps      int
	MaxBurstKBps int
}
