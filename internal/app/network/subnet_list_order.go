package network

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type SubnetPageOptions struct {
	PageOptions
	Order SubnetListOrder
}

type SubnetListOrder int

const (
	SubnetOrderID SubnetListOrder = iota
	SubnetOrderNameAscending
	SubnetOrderNameDescending
)

func (o SubnetListOrder) compare(a, b domain.Subnet) int {
	switch o {
	case SubnetOrderNameAscending:
		if names := strings.Compare(a.Name, b.Name); names != 0 {
			return names
		}
	case SubnetOrderNameDescending:
		if names := strings.Compare(b.Name, a.Name); names != 0 {
			return names
		}
	}
	return strings.Compare(a.ID, b.ID)
}
