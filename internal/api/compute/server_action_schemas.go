package compute

import (
	"encoding/base64"
	"net/netip"
	"slices"
)

var (
	serverNameItems = schema{typeRule("string"), nameFormatRule(), minLengthRule(1), maxLengthRule(255)}
	diskConfigItems = schema{typeRule("string"), enumRule(
		pyValue{kind: pyString, text: "AUTO"}, pyValue{kind: pyString, text: "MANUAL"})}
	imageIDItems     = schema{typeRule("string"), uuidFormatRule()}
	passwordItems    = schema{typeRule("string")}
	nameOrNoneItems  = schema{nameOrNoneRule()}
	trustedCertItems = schema{typeRule("string"), minLengthRule(1)}
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L608-L633
func createImageSchema() schema {
	return closedEnvelope("createImage", []string{"name"},
		property{"name", serverNameItems},
		property{"metadata", imageMetadataItems},
	)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L590-L606
func resizeSchema() schema {
	return closedEnvelope("resize", []string{"flavorRef"},
		property{"flavorRef", schema{typeRule("string", "integer"), minLengthRule(1)}},
		property{diskConfigField, diskConfigItems},
	)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/rescue.py#L17-L30
func rescueSchema() schema {
	return envelopeSchema("rescue", schema{
		typeRule("object", "null"),
		propertiesRule(property{"adminPass", passwordItems}, property{"rescue_image_ref", imageIDItems}),
		closedRule("adminPass", "rescue_image_ref"),
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L507-L588
func rebuildSchema(version microversion) schema {
	properties := []property{
		{"name", serverNameItems},
		{"imageRef", imageIDItems},
		{"adminPass", passwordItems},
		{"metadata", imageMetadataItems},
		{"preserve_ephemeral", booleanSchema()},
		{diskConfigField, diskConfigItems},
		{accessIPv4Field, schema{typeRule("string"), ipFormatRule("ipv4")}},
		{accessIPv6Field, schema{typeRule("string"), ipFormatRule("ipv6")}},
	}
	if !version.atLeast(personalityMicroversion) {
		file := schema{
			typeRule("object"),
			propertiesRule(
				property{"path", schema{typeRule("string")}},
				property{"contents", schema{typeRule("string"), base64FormatRule()}},
			),
			closedRule("path", "contents"),
		}
		properties = append(properties, property{personalityField, schema{typeRule("array"), itemsRule(file)}})
	}
	if version.atLeast(19) {
		properties = append(properties, property{"description", schema{
			typeRule("string", "null"), patternRule(novaDescriptionPattern), minLengthRule(0), maxLengthRule(255),
		}})
	}
	if version.atLeast(rebuildKeyPairMicroversion) {
		properties = append(properties, property{"key_name", nameOrNoneItems})
	}
	if version.atLeast(personalityMicroversion) {
		properties = append(properties, property{"user_data", schema{
			typeRule("string", "null"), base64FormatRule(), maxLengthRule(maxUserData),
		}})
	}
	if version.atLeast(trustedCertsMicroversion) {
		properties = append(properties, property{trustedCertsField, schema{
			typeRule("array", "null"), minItemsRule(1), maxItemsRule(maxTrustedCerts), uniqueItemsRule(),
			itemsRule(trustedCertItems),
		}})
	}
	if version.atLeast(hostnameMicroversion) {
		hostname := hostnameSchema
		if version.atLeast(fqdnHostnameMicroversion) {
			hostname = fqdnHostnameSchema
		}
		properties = append(properties, property{"hostname", hostname})
	}
	return closedEnvelope("rebuild", []string{"imageRef"}, properties...)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/security_groups.py
func securityGroupActionSchema(action string) schema {
	return closedEnvelope(action, []string{"name"},
		property{"name", schema{typeRule("string"), minLengthRule(1)}})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/console_output.py
func consoleOutputSchema() schema {
	return closedEnvelope("os-getConsoleOutput", nil, property{"length", schema{
		typeRule("integer", "string", "null"),
		patternRule(anchoredPattern("^-?[0-9]+$", `^-?[0-9]+$`)),
		minimumRule(-1, "-1"),
	}})
}

func closedEnvelope(name string, required []string, properties ...property) schema {
	return envelopeSchema(name, closedObject(required, properties...))
}

func closedObject(required []string, properties ...property) schema {
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	return schema{typeRule("object"), propertiesRule(properties...), requiredRule(required...), closedRule(names...)}
}

func nameOrNoneRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind == pyNull || (value.kind == pyString && validKeyNameOrNone(value.text)) {
			return nil
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

func ipFormatRule(format string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString {
			return nil
		}
		address, err := netip.ParseAddr(value.text)
		if err == nil && address.Zone() == "" && address.Is4() == (format == "ipv4") {
			return nil
		}
		return invalid(value, path, "%s is not a '%s'", value.repr(), format)
	}
}

func base64FormatRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString {
			return nil
		}
		if _, err := base64.StdEncoding.DecodeString(value.text); err == nil {
			return nil
		}
		return invalid(value, path, "%s is not a 'base64'", value.repr())
	}
}

func uniqueItemsRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		var seen []string
		for _, item := range value.items {
			if slices.Contains(seen, item.repr()) {
				return invalid(value, path, "%s has non-unique elements", value.repr())
			}
			seen = append(seen, item.repr())
		}
		return nil
	}
}
