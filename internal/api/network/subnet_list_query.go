package network

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var errSubnetListCIDR = errors.New("the subnet list CIDR filter requires an address with a prefix length")

type subnetIPVersionFilterError struct {
	value string
}

func (err subnetIPVersionFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", err.value)
}

func parseSubnetListQuery(query url.Values) (app.SubnetListFilter, error) {
	filter := app.SubnetListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		Revisions:    parseRevisionFilter(query),
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		NetworkIDs:   query["network_id"],
		PoolIDs:      query["subnetpool_id"],
		SegmentIDs:   query["segment_id"],
		GatewayIPs:   query["gateway_ip"],
		Tags:         parseTagFilter(query),

		IPv6AddressModes: query["ipv6_address_mode"],
		IPv6RAModes:      query["ipv6_ra_mode"],
	}
	for _, value := range query["ip_version"] {
		version, ok := integers.Parse(value)
		if !ok {
			return app.SubnetListFilter{}, subnetIPVersionFilterError{value: value}
		}
		filter.IPVersions = append(filter.IPVersions, version)
	}
	for _, value := range query["cidr"] {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return app.SubnetListFilter{}, errSubnetListCIDR
		}
		filter.CIDRs = append(filter.CIDRs, prefix)
	}
	dhcpStates, err := parseNativeBooleanFilters(query["enable_dhcp"])
	if err != nil {
		return app.SubnetListFilter{}, err
	}
	filter.DHCPStates = dhcpStates
	filter.Shared, err = parseNativeBooleanFilters(query["shared"])
	if err != nil {
		return app.SubnetListFilter{}, err
	}
	filter.External, err = parseNativeBooleanFilters(query["router:external"])
	if err != nil {
		return app.SubnetListFilter{}, err
	}
	return filter, nil
}
