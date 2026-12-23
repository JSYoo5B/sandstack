package network

import (
	"errors"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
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
	for _, entry := range query["fixed_ips"] {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			if pythontext.TrimSpace(key) == "ip_address_substr" {
				substring := pythontext.TrimSpace(value)
				if strings.Contains(substring, `\`) {
					return app.PortListFilter{}, errors.New("Fixed IP substring filters do not support backslash escaping.")
				}
				filter.FixedAddressSubstrings = append(filter.FixedAddressSubstrings, substring)
				continue
			}
			switch strings.TrimSpace(key) {
			case "ip_address":
				filter.FixedAddresses = append(filter.FixedAddresses, strings.TrimSpace(value))
				continue
			case "subnet_id":
				filter.FixedSubnetIDs = append(filter.FixedSubnetIDs, strings.TrimSpace(value))
				continue
			}
		}
		return app.PortListFilter{}, errors.New("A fixed_ips filter requires ip_address=value, subnet_id=value, or ip_address_substr=value.")
	}
	return filter, nil
}
