package compute

import (
	"encoding/json"
	"net/netip"
)

const (
	accessIPv4Field = "accessIPv4"
	accessIPv6Field = "accessIPv6"
)

// parseAccessIP returns nil for an absent field and the address in Nova's
// stored form otherwise.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L484-L492
func parseAccessIP(fields map[string]json.RawMessage, field string) (*string, error) {
	raw, ok := fields[field]
	if !ok {
		return nil, nil
	}
	text, valid := jsonString(raw)
	address, err := netip.ParseAddr(text)
	if !valid || err != nil || address.Zone() != "" || address.Is4() != (field == accessIPv4Field) {
		return nil, badCreateRequest("Invalid input for field '" + field + "'.")
	}
	stored := address.String()
	return &stored, nil
}

func parseAccessIPs(fields map[string]json.RawMessage) (ipv4, ipv6 *string, err error) {
	if ipv4, err = parseAccessIP(fields, accessIPv4Field); err != nil {
		return nil, nil, err
	}
	if ipv6, err = parseAccessIP(fields, accessIPv6Field); err != nil {
		return nil, nil, err
	}
	return ipv4, ipv6, nil
}
