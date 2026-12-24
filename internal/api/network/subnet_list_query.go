package network

import (
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseSubnetListQuery(query url.Values) (app.SubnetListFilter, error) {
	filter := app.SubnetListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		Revisions:    parseRevisionFilter(query),
		IPVersions:   canonicalIntegers(query["ip_version"]),
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		NetworkIDs:   query["network_id"],
		PoolIDs:      query["subnetpool_id"],
		SegmentIDs:   query["segment_id"],
		GatewayIPs:   canonicalAddresses(query["gateway_ip"]),
		Tags:         parseTagFilter(query),

		IPv6AddressModes: query["ipv6_address_mode"],
		IPv6RAModes:      query["ipv6_ra_mode"],
	}
	var err error
	if filter.CIDRs, err = parseCIDRFilters(query["cidr"]); err != nil {
		return app.SubnetListFilter{}, err
	}
	if filter.DHCPStates, err = parseNativeBooleanFilters(query["enable_dhcp"]); err != nil {
		return app.SubnetListFilter{}, err
	}
	if filter.Shared, err = parseNativeBooleanFilters(query["shared"]); err != nil {
		return app.SubnetListFilter{}, err
	}
	if filter.External, err = parseNativeBooleanFilters(query["router:external"]); err != nil {
		return app.SubnetListFilter{}, err
	}
	return filter, nil
}
