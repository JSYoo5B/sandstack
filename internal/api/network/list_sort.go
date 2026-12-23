package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// The attributes neutron-lib marks as sort keys, among those served here.
var (
	networkSortKeys = []string{"id", "name", "admin_state_up", "status", "project_id", "tenant_id", "mtu",
		"availability_zone_hints"}
	subnetSortKeys = []string{
		"id", "name", "ip_version", "network_id", "subnetpool_id", "cidr", "gateway_ip", "project_id", "tenant_id",
		"enable_dhcp", "segment_id", "ipv6_ra_mode", "ipv6_address_mode",
	}
	portSortKeys = []string{
		"id", "name", "network_id", "admin_state_up", "mac_address", "device_id", "device_owner", "project_id",
		"tenant_id", "status", "ip_allocation",
	}
	routerSortKeys = []string{
		"id", "name", "admin_state_up", "status", "enable_snat", "flavor_id", "project_id", "tenant_id",
	}
	floatingIPSortKeys = []string{
		"id", "router_id", "floating_ip_address", "floating_network_id", "fixed_ip_address", "project_id",
		"tenant_id", "status",
	}
	securityGroupSortKeys     = []string{"id", "name", "project_id", "tenant_id"}
	securityGroupRuleSortKeys = []string{
		"id", "security_group_id", "remote_group_id", "direction", "protocol", "port_range_min", "port_range_max",
		"ethertype", "remote_ip_prefix", "remote_address_group_id", "normalized_cidr", "project_id", "tenant_id",
	}
	addressScopeSortKeys = []string{"id", "name", "ip_version", "shared", "project_id", "tenant_id"}
	addressGroupSortKeys = []string{"id", "name", "description", "project_id"}
	subnetPoolSortKeys   = []string{
		"id", "address_scope_id", "name", "project_id", "tenant_id", "default_quota", "ip_version",
		"default_prefixlen", "min_prefixlen", "max_prefixlen", "is_default", "shared",
	}
	trunkSortKeys = []string{"id", "admin_state_up", "name", "project_id", "tenant_id", "port_id", "status"}
	agentSortKeys = []string{
		"id", "agent_type", "binary", "topic", "host", "admin_state_up", "created_at", "started_at",
		"heartbeat_timestamp", "description", "alive",
	}
	qosPolicySortKeys = []string{"id", "name", "project_id", "tenant_id"}
)

// parseSort pairs sort_key and sort_dir values as Neutron's get_sorts does.
func parseSort(query url.Values, keys ...string) ([]app.SortKey, error) {
	empty := func(value string) bool { return value == "" }
	fields := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(fields) != len(directions) {
		return nil, errors.New("The number of sort_keys and sort_dirs must be same")
	}
	unknown := slices.DeleteFunc(slices.Clone(fields), func(field string) bool { return slices.Contains(keys, field) })
	if len(unknown) > 0 {
		return nil, fmt.Errorf("%s is invalid attribute for sort_keys", pythonList(unknown))
	}
	invalid := slices.DeleteFunc(slices.Clone(directions), func(direction string) bool {
		return direction == "asc" || direction == "desc"
	})
	if len(invalid) > 0 {
		return nil, fmt.Errorf("%s is invalid value for sort_dirs, valid value is 'asc' and 'desc'", pythonList(invalid))
	}
	sorts := make([]app.SortKey, len(fields))
	for i, field := range fields {
		sorts[i] = app.SortKey{Field: field, Descending: directions[i] == "desc"}
	}
	return sorts, nil
}

func pythonList(values []string) string {
	encoded, _ := json.Marshal(values)
	return pythonRepr(encoded)
}
