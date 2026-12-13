package network

import "net/netip"

type SubnetPool struct {
	StandardAttributes
	ID               string
	ProjectID        string
	Name             string
	Description      string
	IPVersion        int
	Prefixes         []netip.Prefix
	DefaultPrefixLen int
	MinPrefixLen     int
	MaxPrefixLen     int
	DefaultQuota     *int
	Shared           bool
	IsDefault        bool
	AddressScopeID   string
	Tags             []string
}
