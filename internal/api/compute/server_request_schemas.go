package compute

import (
	"slices"

	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	tagItems = schema{
		typeRule("string"), patternRule(anchoredPattern("^[^,/]*$", `^[^,/]*$`)),
		minLengthRule(1), maxLengthRule(domaincompute.MaxServerTagLen),
	}
	flavorRefItems  = schema{typeRule("string", "integer"), minLengthRule(1)}
	accessIPv4Items = schema{typeRule("string"), ipFormatRule("ipv4")}
	accessIPv6Items = schema{typeRule("string"), ipFormatRule("ipv6")}
	fqdnItems       = schema{
		typeRule("string"), patternRule(anchoredPattern("^[a-zA-Z0-9-._]*$", `^[a-zA-Z0-9._-]*$`)),
		minLengthRule(1), maxLengthRule(255),
	}
	descriptionItems = schema{
		typeRule("string", "null"), patternRule(novaDescriptionPattern), minLengthRule(0), maxLengthRule(255),
	}
	trustedCertsItems = schema{
		typeRule("array", "null"), minItemsRule(1), maxItemsRule(maxTrustedCerts), uniqueItemsRule(),
		itemsRule(trustedCertItems),
	}
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L153-L421
func createServerSchema(version microversion) schema {
	personality := schema{typeRule("array"), itemsRule(closedObject(nil,
		property{"path", schema{typeRule("string")}},
		property{"contents", schema{typeRule("string"), base64FormatRule()}},
	))}
	properties := []property{
		{"name", serverNameItems},
		{"imageRef", schema{imageRefOrEmptyRule()}},
		{"flavorRef", flavorRefItems},
		{"adminPass", passwordItems},
		{"metadata", imageMetadataItems},
		{"networks", createNetworksSchema(version)},
		{diskConfigField, diskConfigItems},
		{accessIPv4Field, accessIPv4Items},
		{accessIPv6Field, accessIPv6Items},
	}
	if !version.atLeast(personalityMicroversion) {
		properties = append(properties, property{personalityField, personality})
	}
	properties = append(properties,
		property{"availability_zone", serverNameItems},
		property{legacyBlockDeviceField, schema{typeRule("array"), itemsRule(legacyBlockDeviceSchema())}},
		property{blockDeviceField, schema{typeRule("array"), itemsRule(blockDeviceMappingSchema(version))}},
		property{"config_drive", booleanSchema()},
		property{"key_name", serverNameItems},
		property{"min_count", positiveIntegerItems()},
		property{"max_count", positiveIntegerItems()},
		property{"return_reservation_id", booleanSchema()},
		property{"security_groups", schema{typeRule("array"), itemsRule(closedObject(nil,
			property{"name", serverNameItems}))}},
		property{"user_data", schema{typeRule("string"), base64FormatRule(), maxLengthRule(maxUserData)}},
	)
	if version.atLeast(19) {
		properties = append(properties, property{"description", descriptionItems})
	}
	if version.atLeast(createTagsMicroversion) {
		properties = append(properties, property{"tags", schema{
			typeRule("array"), itemsRule(tagItems), maxItemsRule(domaincompute.MaxServerTags),
		}})
	}
	if version.atLeast(trustedCertsMicroversion) {
		properties = append(properties, property{trustedCertsField, trustedCertsItems})
	}
	if version.atLeast(requestedDestinationVersion) {
		properties = append(properties, property{"host", fqdnItems}, property{"hypervisor_hostname", fqdnItems})
	}
	if version.atLeast(hostnameMicroversion) {
		properties = append(properties, property{"hostname", serverHostnameSchema(version)})
	}
	required := []string{"name", "flavorRef"}
	if version.atLeast(37) {
		required = append(required, "networks")
	}
	envelope := []property{{"server", closedObject(required, properties...)}}
	for _, field := range schedulerHintFields {
		envelope = append(envelope, property{field, schedulerHintsSchema})
	}
	return closedObject([]string{"server"}, envelope...)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L423-L505
func updateServerSchema(version microversion) schema {
	properties := []property{
		{"name", serverNameItems},
		{diskConfigField, diskConfigItems},
		{accessIPv4Field, accessIPv4Items},
		{accessIPv6Field, accessIPv6Items},
	}
	if version.atLeast(19) {
		properties = append(properties, property{"description", descriptionItems})
	}
	if version.atLeast(hostnameMicroversion) {
		properties = append(properties, property{"hostname", serverHostnameSchema(version)})
	}
	if version.atLeast(pinnedZoneUpdateVersion) {
		properties = append(properties, property{"pinned_availability_zone", nameOrNoneItems})
	}
	return closedEnvelope("server", nil, properties...)
}

func serverHostnameSchema(version microversion) schema {
	if version.atLeast(fqdnHostnameMicroversion) {
		return fqdnHostnameSchema
	}
	return hostnameSchema
}

func positiveIntegerItems() schema {
	return schema{
		typeRule("integer", "string"), patternRule(anchoredPattern("^[0-9]*$", `^[0-9]*$`)),
		minimumRule(1, "1"), minLengthRule(1),
	}
}

func createNetworksSchema(version microversion) schema {
	properties := []property{
		{"fixed_ip", schema{typeRule("string"), ipAddressRule()}},
		{"port", schema{typeRule("string", "null"), uuidFormatRule()}},
		{"uuid", schema{typeRule("string")}},
	}
	if version.atLeast(37) {
		properties[2].schema = schema{typeRule("string"), uuidFormatRule()}
	}
	if version.atLeast(32) && !version.atLeast(37) || version.atLeast(42) {
		properties = append(properties, property{"tag", tagItems})
	}
	list := schema{typeRule("array"), itemsRule(closedObject(nil, properties...))}
	if !version.atLeast(37) {
		return list
	}
	return schema{func(value pyValue, path []string) *schemaError {
		if list.check(value, path) == nil ||
			value.kind == pyString && slices.Contains([]string{"none", "auto"}, value.text) {
			return nil
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}}
}

func imageRefOrEmptyRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind == pyString && (value.text == "" || isUUIDLike(value.text)) {
			return nil
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

func legacyBlockDeviceProperties() []property {
	uuid := schema{typeRule("string"), uuidFormatRule()}
	return []property{
		{"virtual_name", schema{typeRule("string"), maxLengthRule(255)}},
		{"volume_id", uuid},
		{"snapshot_id", uuid},
		{"volume_size", schema{
			typeRule("integer", "string"), patternRule(anchoredPattern("^[0-9]+$", `^[0-9]+$`)),
			minimumRule(1, "1"), maximumRule(0x7FFFFFFF, "2147483647"),
		}},
		{"device_name", schema{
			typeRule("string"), minLengthRule(1), maxLengthRule(255),
			patternRule(anchoredPattern("^[a-zA-Z0-9._/-]*$", `^[a-zA-Z0-9._/-]*$`)),
		}},
		{"delete_on_termination", booleanSchema()},
		{"no_device", schema{}},
		{"connection_info", schema{typeRule("string"), maxLengthRule(maxBlockDeviceConnectionInfo)}},
	}
}

func legacyBlockDeviceSchema() schema {
	return closedObject(nil, legacyBlockDeviceProperties()...)
}

func blockDeviceMappingSchema(version microversion) schema {
	hint := schema{typeRule("string"), maxLengthRule(255)}
	properties := append(legacyBlockDeviceProperties(),
		property{"source_type", schema{typeRule("string"), enumRule(pyStrings("volume", "image", "snapshot", "blank")...)}},
		property{"uuid", schema{
			typeRule("string"), minLengthRule(1), maxLengthRule(255),
			patternRule(anchoredPattern("^[a-zA-Z0-9._-]*$", `^[a-zA-Z0-9._-]*$`)),
		}},
		property{"image_id", schema{typeRule("string"), uuidFormatRule()}},
		property{"destination_type", schema{typeRule("string"), enumRule(pyStrings("local", "volume")...)}},
		property{"guest_format", hint},
		property{"device_type", hint},
		property{"disk_bus", hint},
		property{"boot_index", schema{
			typeRule("integer", "string", "null"), patternRule(anchoredPattern("^-?[0-9]+$", `^-?[0-9]+$`)),
		}},
	)
	if version == (microversion{2, 32}) || version.atLeast(42) {
		properties = append(properties, property{"tag", tagItems})
	}
	if version.atLeast(blockDeviceVolumeTypeVersion) {
		properties = append(properties, property{"volume_type", schema{
			typeRule("string", "null"), minLengthRule(0), maxLengthRule(maxBlockDeviceVolumeTypeChars),
		}})
	}
	return closedObject(nil, properties...)
}

func pyStrings(texts ...string) []pyValue {
	values := make([]pyValue, len(texts))
	for i, text := range texts {
		values[i] = pyValue{kind: pyString, text: text}
	}
	return values
}
