package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func parseFixedIPRequests(value json.RawMessage, invalid func(reason string) error) ([]app.FixedIPRequest, error) {
	invalidFormat := func(raw json.RawMessage) error {
		return invalid(fmt.Sprintf("Invalid data format for fixed IP: '%s'", pythonText(raw)))
	}
	var entries []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &entries) != nil {
		return nil, invalidFormat(value)
	}
	fixedIPs := make([]app.FixedIPRequest, 0, len(entries))
	var seen []string
	for _, entry := range entries {
		fields, err := readObject(entry)
		if err != nil {
			return nil, invalidFormat(entry)
		}
		var fixedIP app.FixedIPRequest
		if raw, ok := fields["ip_address"]; ok {
			text := pythonText(raw)
			if slices.Contains(seen, text) {
				return nil, invalid(fmt.Sprintf("Duplicate IP address '%s'", text))
			}
			address, reason := parseIPAddressValue(raw)
			if reason != "" {
				return nil, invalid(reason)
			}
			seen = append(seen, text)
			fixedIP.Address = address
		}
		if raw, ok := fields["subnet_id"]; ok {
			if !decodeCreateField(raw, &fixedIP.SubnetID) || !uuids.IsLike(fixedIP.SubnetID) {
				return nil, invalid(fmt.Sprintf("'%s' is not a valid UUID", pythonText(raw)))
			}
			fixedIP.SubnetID = strings.ToLower(fixedIP.SubnetID)
		}
		if raw, ok := fields["delete_subnet"]; ok {
			fixedIP.DeleteSubnet = !pythonFalsy(raw)
		}
		fixedIPs = append(fixedIPs, fixedIP)
	}
	return fixedIPs, nil
}
