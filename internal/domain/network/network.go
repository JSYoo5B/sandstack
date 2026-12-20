package network

type Network struct {
	StandardAttributes
	ID                    string
	Name                  string
	Description           string
	ProjectID             string
	AdminDown             bool
	Down                  bool
	External              bool
	SubnetIDs             []string
	PortSecurityDisabled  bool
	Tags                  []string
	AvailabilityZoneHints []string
	Segment               Segment
}

const (
	ExternalNetworkMTU = 1500
	TenantNetworkMTU   = 1442
)

func (n Network) MTU() int {
	if n.Segment.NetworkType != "" {
		return n.Segment.MTU()
	}
	if n.External {
		return ExternalNetworkMTU
	}
	return TenantNetworkMTU
}

func (n Network) Status() string {
	if n.Down {
		return "DOWN"
	}
	return "ACTIVE"
}
