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
	// Cleared marks a binding that lost its bound state and keeps its host, and
	// Bound one that keeps its bound state after its attributes changed.
	Cleared bool
	Bound   bool
}

// Rebind binds a cleared binding again and, once its attributes changed, any
// other one.
func (b *PortBinding) Rebind(changed bool) {
	b.Cleared = false
	b.Bound = b.Bound && !changed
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
	case b.Host == "" || b.Cleared:
		return VIFTypeUnbound
	case b.Bound || b.Host == BindingHost && b.VNIC() == VNICTypeNormal:
		return VIFTypeOVS
	}
	return VIFTypeBindingFailed
}
