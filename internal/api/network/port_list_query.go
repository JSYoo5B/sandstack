package network

import (
	"errors"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var errPortListAdminState = errors.New("the port list admin_state_up filter requires a boolean")

func parsePortListQuery(query url.Values) (app.PortListFilter, error) {
	for key := range query {
		switch key {
		case "id", "name", "description", "project_id", "tenant_id", "status", "mac_address", "security_groups",
			"admin_state_up", "network_id",
			"device_id", "device_owner", "fixed_ips",
			"limit", "marker", "page_reverse", "sort_key", "sort_dir", "tags", "tags-any", "not-tags", "not-tags-any", "fields",
			bindingHostField:
		default:
			return app.PortListFilter{}, errors.New("The port list query contains an unsupported parameter.")
		}
	}
	states, ok := parseBooleanFilters(query["admin_state_up"])
	if !ok {
		return app.PortListFilter{}, errPortListAdminState
	}
	filter := app.PortListFilter{
		IDs:              query["id"],
		SecurityGroupIDs: query["security_groups"],
		Names:            query["name"],
		Descriptions:     query["description"],
		ProjectIDs:       query["project_id"],
		TenantIDs:        query["tenant_id"],
		Statuses:         query["status"],
		AdminStates:      states,
		NetworkIDs:       query["network_id"],
		DeviceIDs:        query["device_id"],
		DeviceOwners:     query["device_owner"],
		Tags:             parseTagFilter(query),
		BindingHosts:     query[bindingHostField],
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
