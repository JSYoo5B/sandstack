package compute

import domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L18-L92
func createKeyPairSchema(version microversion) schema {
	pattern := anchoredPattern(`^[_\- a-zA-Z0-9]+$`, `^[_\- a-zA-Z0-9]+$`)
	required := []string{"name"}
	if version.atLeast(keyPairImportOnlyMicroversion) {
		pattern = anchoredPattern(`^[_\-\@\. a-zA-Z0-9]+$`, `^[_\-@\. a-zA-Z0-9]+$`)
		required = append(required, "public_key")
	}
	properties := []property{{"name", append(append(schema{}, serverNameItems...),
		typeRule("string"), patternRule(pattern), minLengthRule(1), maxLengthRule(255))}}
	if version.atLeast(2) {
		properties = append(properties, property{"type", schema{typeRule("string"), enumRule(
			pyValue{kind: pyString, text: domaincompute.KeyPairTypeSSH},
			pyValue{kind: pyString, text: domaincompute.KeyPairTypeX509})}})
	}
	properties = append(properties, property{"public_key", schema{typeRule("string")}})
	if version.atLeast(10) {
		properties = append(properties, property{"user_id", schema{typeRule("string")}})
	}
	return closedEnvelope("keypair", required, properties...)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L22-L77
func createServerGroupSchema(version microversion) schema {
	names := []string{domaincompute.PolicyAntiAffinity, domaincompute.PolicyAffinity}
	if version.atLeast(15) {
		names = append(names, domaincompute.PolicySoftAntiAffinity, domaincompute.PolicySoftAffinity)
	}
	choices := make([]pyValue, len(names))
	for i, name := range names {
		choices[i] = pyValue{kind: pyString, text: name}
	}
	policy := schema{typeRule("string"), enumRule(choices...)}
	if version.atLeast(serverGroupRulesMicroversion) {
		rules := schema{
			typeRule("object"),
			propertiesRule(property{maxServerPerHostRule, schema{
				typeRule("integer", "string"),
				patternRule(anchoredPattern("^[0-9]*$", `^[0-9]*$`)),
				minimumRule(1, "1"),
				minLengthRule(1),
			}}),
			closedRule(maxServerPerHostRule),
		}
		return closedEnvelope("server_group", []string{"name", "policy"},
			property{"name", serverNameItems}, property{"policy", policy}, property{"rules", rules})
	}
	policies := schema{
		typeRule("array"), firstItemRule(policy), uniqueItemsRule(), minItemsRule(1), maxItemsRule(1),
	}
	return closedEnvelope("server_group", []string{"name", "policies"},
		property{"name", serverNameItems}, property{"policies", policies})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/attach_interfaces.py#L18-L50
func attachInterfaceSchema(version microversion) schema {
	id := schema{typeRule("string"), uuidFormatRule()}
	fixedIP := closedObject([]string{"ip_address"},
		property{"ip_address", schema{typeRule("string"), ipAddressRule()}})
	properties := []property{
		{"net_id", id},
		{"port_id", id},
		{"fixed_ips", schema{typeRule("array"), minItemsRule(1), maxItemsRule(1), itemsRule(fixedIP)}},
	}
	if version.atLeast(49) {
		properties = append(properties, property{"tag", schema{
			typeRule("string"), patternRule(anchoredPattern("^[^,/]*$", `^[^,/]*$`)),
			minLengthRule(1), maxLengthRule(domaincompute.MaxServerTagLen),
		}})
	}
	return schema{
		typeRule("object"),
		propertiesRule(property{"interfaceAttachment", closedObject(nil, properties...)}),
		closedRule("interfaceAttachment"),
	}
}

func firstItemRule(item schema) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyList || len(value.items) == 0 {
			return nil
		}
		return item.check(value.items[0], appendPath(path, "0"))
	}
}
