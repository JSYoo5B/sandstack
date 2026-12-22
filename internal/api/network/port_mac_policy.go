package network

import (
	"bytes"
	"encoding/json"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// portMACCreatePolicyRule formats the native policy diagnostic after body
// validation. Resource attribute order is independent of top-level JSON order.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py#L199-L255
func portMACCreatePolicyRule(fields map[string]json.RawMessage) string {
	return portMACPolicyRule("create_port", fields)
}

// Update policy checks use attributes_to_update, so even an unchanged MAC or
// an explicit false/empty value contributes its clause. fields contains only
// the validated submitted attributes, without values inherited from the port.
func portMACUpdatePolicyRule(fields map[string]json.RawMessage) string {
	return portMACPolicyRule("update_port", fields)
}

func portMACPolicyRule(action string, fields map[string]json.RawMessage) string {
	attributes := portPolicyAttributes(fields)
	if _, present := fields["mac_address"]; !present {
		attributes = append([]app.PolicyAttribute{{Name: "mac_address"}}, attributes...)
	}
	return app.NewPolicyError(action, attributes).Error()
}

func portPolicyAttributes(fields map[string]json.RawMessage) []app.PolicyAttribute {
	var attributes []app.PolicyAttribute
	for _, name := range []string{
		"mac_address", "fixed_ips", "device_id", "device_owner", "allowed_address_pairs", "port_security_enabled",
	} {
		value, present := fields[name]
		if !present {
			continue
		}
		attribute := app.PolicyAttribute{Name: name}
		if name == "fixed_ips" || name == "allowed_address_pairs" {
			attribute.Keys = portPolicyListKeys(value)
		}
		attributes = append(attributes, attribute)
	}
	return attributes
}

func portPolicyListKeys(value json.RawMessage) []string {
	var items []json.RawMessage
	if json.Unmarshal(value, &items) != nil {
		return nil
	}
	var rules []string
	for _, item := range items {
		decoder := json.NewDecoder(bytes.NewReader(item))
		if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
			continue
		}
		// Python dictionaries preserve the first position of a repeated key.
		// Separate list entries still contribute repeated policy clauses.
		seen := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			name, ok := token.(string)
			if err != nil || !ok {
				break
			}
			var ignored json.RawMessage
			if decoder.Decode(&ignored) != nil {
				break
			}
			if !seen[name] {
				rules = append(rules, name)
				seen[name] = true
			}
		}
	}
	return rules
}
