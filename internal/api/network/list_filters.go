package network

import (
	"net/http"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// The attributes Neutron accepts as list and show query keys.
var (
	networkFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "status",
		"admin_state_up", "mtu", "shared", vlanTransparentField, qinqField, "router:external", "is_default", "tags", "tags-any", "not-tags",
		"not-tags-any", providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField,
	}
	subnetFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "ip_version",
		"network_id", "subnetpool_id", "cidr", "gateway_ip", "enable_dhcp", "ipv6_address_mode",
		"ipv6_ra_mode", "shared", "router:external", "segment_id", "tags", "tags-any", "not-tags", "not-tags-any",
	}
	portFilters = []string{
		"id", "revision_number", "name", "description", "project_id", "tenant_id", "status", "mac_address",
		"security_groups", "admin_state_up", "network_id", "device_id", "device_owner", "fixed_ips",
		bindingHostField, "ip_allocation", "tags", "tags-any", "not-tags", "not-tags-any",
	}
	floatingIPPoolFilters = []string{"subnet_id", "subnet_name", "network_id", "cidr", "project_id", "tenant_id"}
	ipAvailabilityFilters = []string{
		"network_id", "network_name", "project_id", "tenant_id", "total_ips", "used_ips",
		"subnet_ip_availability", "ip_version",
	}
)

// rejectInvalidFilters answers query keys that are not filterable attributes
// with Neutron's filter validation message.
func rejectInvalidFilters(w http.ResponseWriter, rawQuery string, filters ...string) bool {
	invalid := slices.DeleteFunc(webob.QueryNames(rawQuery), func(key string) bool {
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
