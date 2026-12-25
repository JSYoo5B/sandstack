package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/definitions/network.py#L41-L83
var networkAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{{name: "name", post: true, put: true, check: checkNameStringAttribute}},
	readOnlyAttributes("subnets"),
	[]attributeSpec{{name: "admin_state_up", post: true, put: true, check: checkBooleanAttribute}},
	readOnlyAttributes("status"),
	[]attributeSpec{
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "shared", post: true, put: true, check: checkBooleanAttribute},
		{name: availabilityZoneHintsField, post: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseAvailabilityZoneHints(value)
			return err
		}},
	},
	readOnlyAttributes("availability_zones", "ipv4_address_scope", "ipv6_address_scope"),
	[]attributeSpec{
		{name: isDefaultField, post: true, put: true, check: checkConvertedBoolean},
		{name: externalField, post: true, put: true, check: checkConvertedBoolean},
	},
	readOnlyAttributes("l2_adjacency"),
	[]attributeSpec{
		{name: segmentsField, post: true, put: true, check: checkProviderAttribute},
		{name: mtuField, post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseMTU(value)
			return err
		}},
		{name: "port_security_enabled", post: true, put: true, check: checkBooleanAttribute},
		{name: providerNetworkTypeField, post: true, put: true, check: checkProviderAttribute},
		{name: providerPhysicalNetworkField, post: true, put: true, check: checkProviderAttribute},
		{name: providerSegmentationIDField, post: true, put: true, check: checkProviderAttribute},
		{name: qosPolicyIDField, post: true, put: true, check: checkConvertedUUIDOrNone},
		{name: "description", post: true, put: true, check: checkDescriptionAttribute},
		{name: vlanTransparentField, post: true, check: checkConvertedBoolean},
		{name: qinqField, post: true, check: checkConvertedBoolean},
	},
	readOnlyAttributes("revision_number", "created_at", "updated_at"),
	readOnlyAttributes(tagAttributes...),
	[]attributeSpec{{name: "project_id", post: true}},
	networkDNSAttributeSpecs,
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/definitions/subnet.py#L31-L152
var subnetAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, check: checkNameStringAttribute},
		{name: "ip_version", post: true, required: true, check: checkIPVersion},
		{name: "network_id", post: true, required: true, check: checkUUIDAttribute},
		{name: "subnetpool_id", post: true, check: checkSubnetPoolID},
		{name: "prefixlen", post: true, check: checkNonNegativeInteger},
		{name: "cidr", post: true, check: checkSubnetCIDR},
		{name: "gateway_ip", post: true, put: true, check: checkIPAddressOrNoneAttribute},
		{name: "allocation_pools", post: true, put: true, check: checkAllocationPools},
		{name: "dns_nameservers", post: true, put: true, check: checkNameservers},
		{name: "host_routes", post: true, put: true, check: checkHostRoutes},
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "enable_dhcp", post: true, put: true, check: checkBooleanAttribute},
		{name: "ipv6_ra_mode", post: true, check: checkIPv6Mode},
		{name: "ipv6_address_mode", post: true, check: checkIPv6Mode},
	},
	readOnlyAttributes("shared"),
	[]attributeSpec{
		{name: "use_default_subnetpool", post: true, check: checkConvertedBoolean},
		{name: "description", post: true, put: true, check: checkDescriptionAttribute},
	},
	readOnlyAttributes("router:external"),
	[]attributeSpec{
		{name: segmentIDField, post: true, put: true, check: checkConvertedUUIDOrNone},
		{name: serviceTypesField, post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseServiceTypes(value)
			return err
		}},
		{name: dnsPublishFixedIPField, post: true, put: true, check: checkConvertedBoolean},
	},
	readOnlyAttributes("revision_number", "created_at", "updated_at"),
	readOnlyAttributes(tagAttributes...),
	[]attributeSpec{{name: "project_id", post: true}},
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/definitions/port.py#L33-L112
var portAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, check: checkNameStringAttribute},
		{name: "network_id", post: true, required: true, check: checkUUIDAttribute},
		{name: "admin_state_up", post: true, put: true, check: checkBooleanAttribute},
		{name: "mac_address", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseCreatePortMAC(value)
			return err
		}},
		{name: "fixed_ips", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parsePortFixedIPs(value)
			return err
		}},
		{name: "device_id", post: true, put: true, check: checkPortDevice},
		{name: "device_owner", post: true, put: true, check: checkPortDevice},
		{name: "tenant_id", post: true, check: checkStringAttribute},
	},
	readOnlyAttributes("status"),
	[]attributeSpec{
		{name: "allowed_address_pairs", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseAllowedAddressPairs(value)
			return err
		}},
		{name: bindingHostField, post: true, put: true},
		{name: bindingVNICField, post: true, put: true, check: checkPortBinding},
		{name: bindingProfileField, post: true, put: true, check: checkPortBinding},
	},
	readOnlyAttributes("binding:vif_type", "binding:vif_details"),
	[]attributeSpec{
		{name: "description", post: true, put: true, check: checkDescriptionAttribute},
		{name: "extra_dhcp_opts", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseExtraDHCPOptions(value)
			return err
		}},
		{name: "port_security_enabled", post: true, put: true, check: checkBooleanAttribute},
		{name: qosPolicyIDField, post: true, put: true, check: checkConvertedUUIDOrNone},
		{name: "qos_network_policy_id"},
		{name: "security_groups", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parsePortSecurityGroups(value)
			return err
		}},
		{name: "tags", post: true, check: func(_ string, value json.RawMessage) error {
			if _, err := parseTagList(value); err != nil {
				return portTagsError{reason: err.Error()}
			}
			return nil
		}},
	},
	readOnlyAttributes("revision_number", "created_at", "updated_at"),
	[]attributeSpec{{name: "project_id", post: true}},
	readOnlyAttributes("ip_allocation", "trunk_details"),
	readOnlyAttributes(tagFilterAttributes...),
	portDNSAttributeSpecs,
	portSchedulingAttributeSpecs,
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/definitions/subnetpool.py#L33-L130
var subnetPoolAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, required: true},
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "prefixes", post: true, put: true, required: true},
		{name: "default_quota", post: true, put: true},
	},
	readOnlyAttributes("ip_version"),
	[]attributeSpec{
		{name: "default_prefixlen", post: true, put: true},
		{name: "min_prefixlen", post: true, put: true},
		{name: "max_prefixlen", post: true, put: true},
		{name: "is_default", post: true, put: true},
		{name: "shared", post: true},
		{name: "address_scope_id", post: true, put: true},
		{name: "description", post: true, put: true},
	},
	readOnlyAttributes(tagAttributes...),
	readOnlyAttributes("revision_number", "created_at", "updated_at"),
	[]attributeSpec{{name: "project_id", post: true}},
)

func (h handler) checkCoreRequest(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte, resource string,
	specs []attributeSpec, create bool,
) bool {
	if h.policyCaller(r).rejectForeignProject(w, data, resource, projectID) {
		return false
	}
	err := checkRequestAttributes(data, resource, specs, create)
	if err == nil {
		return true
	}
	if !writeDescriptionError(w, err) && !writeRequestError(w, err) && !writeAvailabilityZoneError(w, err) {
		writePortRequestError(w, err)
	}
	return false
}

func checkConvertedBoolean(field string, value json.RawMessage) error {
	var converted *bool
	attributes := resourceAttributes{fields: map[string]json.RawMessage{field: value}}
	if err := attributes.boolean(field, &converted); err != nil {
		return err
	}
	return nil
}

func checkConvertedUUIDOrNone(field string, value json.RawMessage) error {
	var converted *string
	attributes := resourceAttributes{fields: map[string]json.RawMessage{field: value}}
	if err := attributes.uuidOrNone(field, &converted); err != nil {
		return err
	}
	return nil
}

func checkProviderAttribute(field string, value json.RawMessage) error {
	_, _, err := parseProviderRequest(map[string]json.RawMessage{field: value})
	return err
}

func checkPortDevice(field string, value json.RawMessage) error {
	_, err := parsePortDevice(field, value)
	return err
}

func checkPortBinding(field string, value json.RawMessage) error {
	_, err := parsePortBinding(map[string]json.RawMessage{field: value})
	return err
}

func checkIPVersion(field string, value json.RawMessage) error {
	version, ok := pythonInteger(value)
	if !ok {
		return invalidResourceInput("'%s' is not an integer", pythonText(value))
	}
	if version != 4 && version != 6 {
		return invalidAttribute(field, fmt.Sprintf("%d is not in valid_values", version))
	}
	return nil
}

func checkNonNegativeInteger(field string, value json.RawMessage) error {
	var converted *int
	attributes := resourceAttributes{fields: map[string]json.RawMessage{field: value}}
	if err := attributes.integer(field, &converted, true); err != nil {
		return err
	}
	return nil
}

func checkSubnetPoolID(field string, value json.RawMessage) error {
	if pythonText(value) == domain.PrefixDelegationPoolID {
		return nil
	}
	return checkUUIDOrNoneAttribute(field, value)
}

func checkSubnetCIDR(_ string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	text := pythonText(value)
	_, err := parseSubnetCIDR(text)
	if err != nil {
		return invalidResourceInput("%s is not in a CIDR format", text)
	}
	if !strings.Contains(text, "/") {
		return nil
	}
	if _, ok := parseSubnetText(value); !ok {
		return invalidAttribute("cidr", fmt.Sprintf("'%s' is not a valid IP subnet", text))
	}
	return nil
}

func checkIPv6Mode(field string, value json.RawMessage) error {
	_, err := parseIPv6Mode(field, value)
	return err
}

func jsonList(value json.RawMessage) ([]json.RawMessage, bool) {
	var items []json.RawMessage
	err := json.Unmarshal(value, &items)
	return items, err == nil && items != nil
}

func pythonReprSet(reprs []string) string {
	if len(reprs) == 0 {
		return "set()"
	}
	return "{" + strings.Join(reprs, ", ") + "}"
}

func checkDictKeys(value json.RawMessage, first, second string) (map[string]json.RawMessage, string) {
	fields, err := readObject(value)
	if err != nil {
		return nil, fmt.Sprintf("Invalid input. '%s' must be a dictionary with keys: ['%s', '%s']",
			pythonText(value), first, second)
	}
	_, hasFirst := fields[first]
	_, hasSecond := fields[second]
	if len(fields) != 2 || !hasFirst || !hasSecond {
		provided := make([]string, 0, len(fields))
		for key := range fields {
			provided = append(provided, pythontext.Repr(key))
		}
		slices.Sort(provided)
		return nil, fmt.Sprintf("Validation of dictionary's keys failed. Expected keys: {'%s', '%s'} "+
			"Provided keys: %s", first, second, pythonReprSet(provided))
	}
	return fields, ""
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/converters.py
func checkAllocationPools(field string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	invalidFormat := invalidResourceInput("Invalid data format for allocation pools")
	items, ok := jsonList(value)
	if !ok {
		var empty any
		if json.Unmarshal(value, &empty) == nil && (empty == "" || len(asObject(empty)) == 0 && asObject(empty) != nil) {
			return nil
		}
		return invalidFormat
	}
	for _, item := range items {
		if _, err := readObject(item); err != nil {
			return invalidFormat
		}
	}
	for _, item := range items {
		pool, reason := checkDictKeys(item, "start", "end")
		if reason != "" {
			return invalidAttribute(field, reason)
		}
		for _, key := range []string{"start", "end"} {
			if _, reason := parseIPAddressValue(pool[key]); reason != "" {
				return invalidAttribute(field, reason)
			}
		}
	}
	return nil
}

func asObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func checkNameservers(field string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	items, ok := jsonList(value)
	if !ok {
		var decoded any
		if json.Unmarshal(value, &decoded) == nil && emptyPythonValue(decoded) && decoded != false && decoded != 0.0 {
			return nil
		}
		if items, ok = iterateNameservers(value); !ok {
			return invalidAttribute(field, fmt.Sprintf("Invalid data format for nameserver: '%s'", pythonText(value)))
		}
	}
	var seen [][]byte
	for _, item := range items {
		if _, reason := parseIPAddressValue(item); reason != "" {
			return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid nameserver. %s", pythonText(item), reason))
		}
		text := []byte(pythonText(item))
		if slices.ContainsFunc(seen, func(other []byte) bool { return bytes.Equal(other, text) }) {
			return invalidAttribute(field, fmt.Sprintf("Duplicate nameserver '%s'", text))
		}
		seen = append(seen, text)
	}
	return nil
}

// iterateNameservers reads the characters of a string or the keys of an object,
// which is what Python yields for them.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/__init__.py#L867-L901
func iterateNameservers(value json.RawMessage) ([]json.RawMessage, bool) {
	var parts []string
	var text string
	if json.Unmarshal(value, &text) == nil {
		parts = strings.Split(text, "")
	} else if _, names, err := readOrderedObject(value); err == nil {
		parts = names
	} else {
		return nil, false
	}
	items := make([]json.RawMessage, len(parts))
	for i, part := range parts {
		items[i], _ = json.Marshal(part)
	}
	return items, true
}

func checkHostRoutes(field string, value json.RawMessage) error {
	if string(value) == "null" {
		return nil
	}
	items, ok := jsonList(value)
	if !ok {
		return invalidAttribute(field, fmt.Sprintf("Invalid data format for hostroute: '%s'", pythonText(value)))
	}
	var seen []string
	for _, item := range items {
		route, reason := checkDictKeys(item, "destination", "nexthop")
		if reason != "" {
			return invalidAttribute(field, reason)
		}
		destination := pythonText(route["destination"])
		prefix, err := netip.ParsePrefix(destination)
		if err != nil || prefix != prefix.Masked() {
			return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid CIDR", destination))
		}
		if prefix.Addr().IsLoopback() {
			return invalidAttribute(field, fmt.Sprintf("'%s' is not a routable CIDR", destination))
		}
		if _, reason := parseIPAddressValue(route["nexthop"]); reason != "" {
			return invalidAttribute(field, reason)
		}
		key := destination + " " + pythonText(route["nexthop"])
		if slices.Contains(seen, key) {
			return invalidAttribute(field, fmt.Sprintf("Duplicate hostroute '%s'", pythonRepr(item)))
		}
		seen = append(seen, key)
	}
	return nil
}
