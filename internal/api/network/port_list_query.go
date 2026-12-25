package network

import (
	"errors"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/addresslike"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func parsePortListQuery(query url.Values) (app.PortListFilter, error) {
	states, err := parseNativeBooleanFilters(query["admin_state_up"])
	if err != nil {
		return app.PortListFilter{}, err
	}
	filter := app.PortListFilter{
		IDs:              query["id"],
		SecurityGroupIDs: query["security_groups"],
		Names:            query["name"],
		Descriptions:     query["description"],
		Revisions:        parseRevisionFilter(query),
		ProjectIDs:       query["project_id"],
		TenantIDs:        query["tenant_id"],
		Statuses:         query["status"],
		AdminStates:      states,
		NetworkIDs:       query["network_id"],
		DeviceIDs:        query["device_id"],
		DeviceOwners:     query["device_owner"],
		Tags:             parseTagFilter(query),
		BindingHosts:     query[bindingHostField],
		IPAllocations:    query["ip_allocation"],
	}
	for _, value := range query["mac_address"] {
		filter.MACAddresses = append(filter.MACAddresses, normalizePortMACFilter(value))
	}
	if err := parseFixedIPsFilter(query["fixed_ips"], &filter); err != nil {
		return app.PortListFilter{}, err
	}
	return filter, nil
}

// parseFixedIPsFilter converts entries as neutron-lib does and, like the port
// query, ignores keys it does not filter by.
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L118-L148
func parseFixedIPsFilter(entries []string, filter *app.PortListFilter) error {
	if len(entries) == 1 && entries[0] == "True" {
		return nil
	}
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		key, value = pythontext.TrimSpace(key), pythontext.TrimSpace(value)
		if !ok || key == "" {
			return fixedIPsFilterError{entry: entry}
		}
		switch key {
		case "ip_address_substr":
			if addresslike.EscapeDependsOnDatabase(value) {
				return errors.New("Fixed IP substring filters do not support backslash escaping.")
			}
			filter.FixedAddressSubstrings = append(filter.FixedAddressSubstrings, value)
		case "ip_address":
			filter.FixedAddresses = append(filter.FixedAddresses, value)
		case "subnet_id":
			filter.FixedSubnetIDs = append(filter.FixedSubnetIDs, value)
		}
	}
	return nil
}

type fixedIPsFilterError struct{ entry string }

func (e fixedIPsFilterError) Error() string {
	return "Invalid input for operation: '" + e.entry + "' is not of the form <key>=[value]."
}
