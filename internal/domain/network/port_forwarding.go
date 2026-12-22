package network

import "net/netip"

type PortForwarding struct {
	ID             string
	FloatingIPID   string
	InternalPortID string
	InternalIP     netip.Addr
	Protocol       string
	ExternalPort   int
	InternalPort   int
	Description    string
}
