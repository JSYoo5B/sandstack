package network

import (
	"net/http"
	"slices"
)

// The attributes Neutron accepts as list and show query keys.
var (
	networkFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "status",
		"admin_state_up", "mtu", "shared", "router:external", "is_default", "tags", "tags-any", "not-tags",
		"not-tags-any", providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField,
	}
	subnetFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "ip_version",
		"network_id", "subnetpool_id", "cidr", "gateway_ip", "enable_dhcp", "ipv6_address_mode",
		"ipv6_ra_mode", "shared", "segment_id", "tags", "tags-any", "not-tags", "not-tags-any",
	}
	portFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "status", "mac_address",
		"security_groups", "admin_state_up", "network_id", "device_id", "device_owner", "fixed_ips",
		bindingHostField, "tags", "tags-any", "not-tags", "not-tags-any",
	}
)

// rejectInvalidFilters answers query keys that are not filterable attributes
// with Neutron's filter validation message.
func rejectInvalidFilters(w http.ResponseWriter, rawQuery string, filters ...string) bool {
	invalid := slices.DeleteFunc(orderedQueryKeys(rawQuery), func(key string) bool {
		switch key {
		case "limit", "marker", "page_reverse", "sort_key", "sort_dir", "fields":
			return true
		}
		return slices.Contains(filters, key)
	})
	if len(invalid) == 0 {
		return false
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest", pythonList(invalid)+" is invalid attribute for filtering")
	return true
}
