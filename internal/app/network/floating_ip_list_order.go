package network

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type FloatingIPPageOptions struct {
	PageOptions
	Order FloatingIPListOrder
}

type FloatingIPListOrder int

const (
	FloatingIPOrderID FloatingIPListOrder = iota
	FloatingIPOrderAddressAscending
	FloatingIPOrderAddressDescending
)

func (o FloatingIPListOrder) compare(a, b domain.FloatingIP) int {
	switch o {
	case FloatingIPOrderAddressAscending:
		if addresses := strings.Compare(a.FloatingAddress.String(), b.FloatingAddress.String()); addresses != 0 {
			return addresses
		}
	case FloatingIPOrderAddressDescending:
		if addresses := strings.Compare(b.FloatingAddress.String(), a.FloatingAddress.String()); addresses != 0 {
			return addresses
		}
	}
	return strings.Compare(a.ID, b.ID)
}
