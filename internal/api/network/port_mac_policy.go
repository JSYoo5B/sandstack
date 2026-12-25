package network

import (
	"bytes"
	"encoding/json"
	"slices"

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
		"mac_address", "fixed_ips", "device_id", "device_owner", "allowed_address_pairs", bindingVNICField,
		bindingHostField, bindingProfileField, "port_security_enabled", qosPolicyIDField,
	} {
		value, present := fields[name]
		if !present {
			continue
		}
		attribute := app.PolicyAttribute{Name: name}
		if name == "fixed_ips" || name == "allowed_address_pairs" {
			attribute.ItemKeys = portPolicyListKeys(value)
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
	// Separate list entries contribute repeated policy clauses.
	var rules []string
	for _, item := range items {
		rules = append(rules, policyKeys(item)...)
	}
	return rules
}

// policyKeys lists the keys of an object once each, in the order they were
// first sent, as a Python dictionary holds them.
func policyKeys(object json.RawMessage) []string {
	decoder := json.NewDecoder(bytes.NewReader(object))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	var keys []string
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
		if !slices.Contains(keys, name) {
			keys = append(keys, name)
		}
	}
	return keys
}
