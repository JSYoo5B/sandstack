package network

import (
	"cmp"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type NetworkPageOptions struct {
	PageOptions
	Order NetworkListOrder
}

type NetworkListOrder int

const (
	NetworkOrderID NetworkListOrder = iota
	NetworkOrderNameAscending
	NetworkOrderNameDescending
	NetworkOrderMTUAscending
	NetworkOrderMTUDescending
)

func (o NetworkListOrder) compare(a, b domain.Network) int {
	switch o {
	case NetworkOrderNameAscending:
		if names := strings.Compare(a.Name, b.Name); names != 0 {
			return names
		}
	case NetworkOrderNameDescending:
		if names := strings.Compare(b.Name, a.Name); names != 0 {
			return names
		}
	case NetworkOrderMTUAscending:
		if mtus := cmp.Compare(a.MTU(), b.MTU()); mtus != 0 {
			return mtus
		}
	case NetworkOrderMTUDescending:
		if mtus := cmp.Compare(b.MTU(), a.MTU()); mtus != 0 {
			return mtus
		}
	}
	return strings.Compare(a.ID, b.ID)
}
