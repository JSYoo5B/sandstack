package network

import "net/netip"

type PortIPExhaustedError struct{ NetworkID string }

func (e *PortIPExhaustedError) Error() string { return ErrPortIPExhausted.Error() }
func (e *PortIPExhaustedError) Unwrap() error { return ErrPortIPExhausted }

type PortInvalidIPForSubnetError struct{ Address netip.Addr }

func (e *PortInvalidIPForSubnetError) Error() string { return ErrPortInvalidIPForSubnet.Error() }
func (e *PortInvalidIPForSubnetError) Unwrap() error { return ErrPortInvalidIPForSubnet }

type PortInvalidIPForNetworkError struct{ Address netip.Addr }

func (e *PortInvalidIPForNetworkError) Error() string { return ErrPortInvalidIPForNetwork.Error() }
func (e *PortInvalidIPForNetworkError) Unwrap() error { return ErrPortInvalidIPForNetwork }

type FloatingIPInvalidIPForSubnetError struct{ Address netip.Addr }

func (e *FloatingIPInvalidIPForSubnetError) Error() string {
	return ErrFloatingIPInvalidIPForSubnet.Error()
}
func (e *FloatingIPInvalidIPForSubnetError) Unwrap() error { return ErrFloatingIPInvalidIPForSubnet }
