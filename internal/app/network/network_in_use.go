package network

import "strings"

type NetworkInUseError struct {
	NetworkID string
	PortIDs   []string
}

func (e *NetworkInUseError) Error() string {
	return ErrNetworkInUse.Error() + ": " + strings.Join(e.PortIDs, ",")
}

func (e *NetworkInUseError) Unwrap() error { return ErrNetworkInUse }
