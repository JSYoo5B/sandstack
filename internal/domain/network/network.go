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
	IsDefault             bool
	SubnetIDs             []string
	PortSecurityDisabled  bool
	Tags                  []string
	AvailabilityZoneHints []string
	Segments              []Segment
	ConfiguredMTU         int
	QoSPolicyID           string
	VLANTransparent       bool
	QinQ                  bool
}

const (
	ExternalNetworkMTU = 1500
	TenantNetworkMTU   = 1442
)

func (n Network) MTU() int {
	if n.ConfiguredMTU > 0 {
		return n.ConfiguredMTU
	}
	return n.MaxMTU()
}

func (n Network) MaxMTU() int {
	if len(n.Segments) > 0 {
		mtu := 0
		for _, segment := range n.Segments {
			if value := segment.MTU(); value > 0 && (mtu == 0 || value < mtu) {
				mtu = value
			}
		}
		if mtu == 0 {
			return ExternalNetworkMTU
		}
		return mtu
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
