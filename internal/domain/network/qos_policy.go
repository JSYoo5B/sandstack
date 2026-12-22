package network

type QoSPolicy struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Shared      bool
	Rules       []QoSRule
	StandardAttributes
}

const (
	QoSRuleBandwidthLimit   = "bandwidth_limit"
	QoSRuleDSCPMarking      = "dscp_marking"
	QoSRuleMinimumBandwidth = "minimum_bandwidth"

	QoSDirectionEgress = "egress"
)

// QoSRule holds one rule of any type. Only the fields of its Type are set, and
// Direction is empty for rules that have none.
type QoSRule struct {
	ID           string
	Type         string
	MaxKBps      int
	MaxBurstKBps int
	MinKBps      int
	DSCPMark     int
	Direction    string
}
