package network

const (
	// BindingHost is the only host that can bind ports.
	BindingHost = "sandstack"

	VNICTypeNormal = "normal"

	VIFTypeUnbound       = "unbound"
	VIFTypeOVS           = "ovs"
	VIFTypeBindingFailed = "binding_failed"
)

// IP allocation states of a port. An empty value means immediate.
const (
	IPAllocationImmediate = "immediate"
	IPAllocationDeferred  = "deferred"
	IPAllocationNone      = "none"
)

// PortBinding holds the requested binding of a port. An empty VNICType means
// normal, and Profile is a JSON object or empty.
type PortBinding struct {
	Host     string
	VNICType string
	Profile  string
	Trunked  bool
}

func (b PortBinding) VNIC() string {
	if b.VNICType == "" {
		return VNICTypeNormal
	}
	return b.VNICType
}

// VIFType reports how the port is bound.
func (b PortBinding) VIFType() string {
	switch {
	case b.Trunked:
		return VIFTypeOVS
	case b.Host == "":
		return VIFTypeUnbound
	case b.Host == BindingHost && b.VNIC() == VNICTypeNormal:
		return VIFTypeOVS
	}
	return VIFTypeBindingFailed
}
