package network

import (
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
	}
	return strings.Compare(a.ID, b.ID)
}
