package network

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type SecurityGroupPageOptions struct {
	PageOptions
	Order SecurityGroupListOrder
}

type SecurityGroupListOrder int

const (
	SecurityGroupOrderID SecurityGroupListOrder = iota
	SecurityGroupOrderNameAscending
	SecurityGroupOrderNameDescending
)

func (o SecurityGroupListOrder) compare(a, b domain.SecurityGroup) int {
	switch o {
	case SecurityGroupOrderNameAscending:
		if names := strings.Compare(a.Name, b.Name); names != 0 {
			return names
		}
	case SecurityGroupOrderNameDescending:
		if names := strings.Compare(b.Name, a.Name); names != 0 {
			return names
		}
	}
	return strings.Compare(a.ID, b.ID)
}
