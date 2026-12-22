package network

import (
	"net/netip"
	"strconv"
)

type PortForwarding struct {
	ID             string
	FloatingIPID   string
	InternalPortID string
	InternalIP     netip.Addr
	Protocol       string
	ExternalPorts  PortRange
	InternalPorts  PortRange
	Description    string
}

type PortRange struct {
	Start int
	End   int
}

// Single returns the port of a one-port range and zero for a longer range.
func (r PortRange) Single() int {
	if r.Start == r.End {
		return r.Start
	}
	return 0
}

func (r PortRange) String() string {
	return strconv.Itoa(r.Start) + ":" + strconv.Itoa(r.End)
}

func (r PortRange) Overlaps(other PortRange) bool {
	return max(r.Start, other.Start) <= min(r.End, other.End)
}
