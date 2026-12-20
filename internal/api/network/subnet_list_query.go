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
var errSubnetListDHCP = errors.New("the subnet list enable_dhcp filter requires a boolean")

type subnetIPVersionFilterError struct {
	value string
}

func (err subnetIPVersionFilterError) Error() string {
	return fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", err.value)
}

func parseSubnetListQuery(query url.Values) (app.SubnetListFilter, error) {
	for field := range query {
		switch field {
		case "id", "name", "description", "project_id", "tenant_id", "ip_version", "network_id", "cidr",
			"gateway_ip", "enable_dhcp", "limit", "marker", "page_reverse", "sort_key", "sort_dir",
			"tags", "tags-any", "not-tags", "not-tags-any", "fields":
		default:
			return app.SubnetListFilter{}, errors.New("the subnet list query contains an unsupported parameter")
		}
	}
	filter := app.SubnetListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		NetworkIDs:   query["network_id"],
		GatewayIPs:   query["gateway_ip"],
		Tags:         parseTagFilter(query),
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
	dhcpStates, ok := parseBooleanFilters(query["enable_dhcp"])
	if !ok {
		return app.SubnetListFilter{}, errSubnetListDHCP
	}
	filter.DHCPStates = dhcpStates
	return filter, nil
}
