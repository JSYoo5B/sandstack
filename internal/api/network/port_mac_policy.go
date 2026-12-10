package network

import (
	"bytes"
	"encoding/json"
	"strings"
)

// portMACCreatePolicyRule formats the native policy diagnostic after body
// validation. Resource attribute order is independent of top-level JSON order.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py#L199-L255
func portMACCreatePolicyRule(fields map[string]json.RawMessage) string {
	rule := "(rule:create_port and rule:create_port:mac_address)"
	for _, attribute := range []string{"fixed_ips", "allowed_address_pairs", "port_security_enabled"} {
		value, present := fields[attribute]
		if !present {
			continue
		}
		attributeRule := "rule:create_port:" + attribute
		if attribute != "port_security_enabled" {
			if subrules := portMACPolicyListSubrules(attribute, value); len(subrules) > 0 {
				attributeRule = "(" + attributeRule + " and (" + strings.Join(subrules, " and ") + "))"
			}
		}
		rule = "(" + rule + " and " + attributeRule + ")"
	}
	return rule + " is disallowed by policy"
}

func portMACPolicyListSubrules(attribute string, value json.RawMessage) []string {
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
				rules = append(rules, "rule:create_port:"+attribute+":"+name)
				seen[name] = true
			}
		}
	}
	return rules
}
