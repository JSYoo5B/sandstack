package network

import "net/netip"

type PortIPAllocatedError struct {
	Address  netip.Addr
	SubnetID string
}

func (e *PortIPAllocatedError) Error() string {
	return "IP address " + e.Address.String() + " already allocated in subnet " + e.SubnetID
}

func (e *PortIPAllocatedError) Unwrap() error { return ErrPortIPAlreadyAllocated }
