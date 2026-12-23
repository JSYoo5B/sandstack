package network

type QoSPolicy struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Rules       []QoSRule
	IsDefault   bool
	Tags        []string
	StandardAttributes
}

const (
	QoSRuleBandwidthLimit    = "bandwidth_limit"
	QoSRuleDSCPMarking       = "dscp_marking"
	QoSRuleMinimumBandwidth  = "minimum_bandwidth"
	QoSRuleMinimumPacketRate = "minimum_packet_rate"
	QoSRulePacketRateLimit   = "packet_rate_limit"

	QoSDirectionIngress = "ingress"
	QoSDirectionEgress  = "egress"
	QoSDirectionAny     = "any"
)

// QoSRule holds one rule of any type. Only the fields of its Type are set, and
// Direction is empty for rules that have none.
type QoSRule struct {
	ID           string
	Type         string
	MaxKBps      int
	MaxBurstKBps int
	MinKBps      int
	MaxKPPS      int
	MaxBurstKPPS int
	MinKPPS      int
	DSCPMark     int
	Direction    string
}
