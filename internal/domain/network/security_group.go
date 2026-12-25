package network

import (
	"errors"
	"net/netip"
)

var ErrSecurityGroupConflict = errors.New(
	"Error Cannot apply both stateful and stateless security groups on the same port " +
		"at the same time while attempting the operation.")

type SecurityGroup struct {
	StandardAttributes
	ID          string
	Name        string
	Description string
	ProjectID   string
	Stateful    bool
	Rules       []SecurityGroupRule
	Tags        []string
}

type SecurityGroupRule struct {
	StandardAttributes
	ID              string
	Description     string
	NullDescription bool
	Direction       string
	EtherType       string
	Protocol        string
	PortRangeMin    *int
	PortRangeMax    *int
	RemoteGroupID   string
	RemoteIPPrefix  netip.Prefix

	RemoteAddressGroupID string
	ProjectID            string
}
