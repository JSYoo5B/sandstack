package network

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type RouterPageOptions struct {
	PageOptions
	Order RouterListOrder
}

type RouterListOrder int

const (
	RouterOrderID RouterListOrder = iota
	RouterOrderNameAscending
	RouterOrderNameDescending
)

func (o RouterListOrder) compare(a, b domain.Router) int {
	switch o {
	case RouterOrderNameAscending:
		if names := strings.Compare(a.Name, b.Name); names != 0 {
			return names
		}
	case RouterOrderNameDescending:
		if names := strings.Compare(b.Name, a.Name); names != 0 {
			return names
		}
	}
	return strings.Compare(a.ID, b.ID)
}
