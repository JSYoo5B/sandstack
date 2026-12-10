package network

import "errors"

var ErrPortMACAddressForbidden = errors.New("only the network owner may request a port MAC address")
var ErrPortMACAddressInUse = errors.New("MAC address is already in use on the network")

type PortMACAddressInUseError struct {
	MACAddress string
	NetworkID  string
}

func (e *PortMACAddressInUseError) Error() string { return ErrPortMACAddressInUse.Error() }
func (e *PortMACAddressInUseError) Unwrap() error { return ErrPortMACAddressInUse }
