package volume

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	nullSchema           = schemaOf(typeIs("null"))
	optionalUUIDSchema   = schemaOf(oneOf(nullSchema, uuidSchema))
	optionalBoolSchema   = schemaOf(oneOf(nullSchema, booleanSchema))
	zeroMinNameSchema    = schemaOf(typeIs("string", "null"), minLength(0), maxLength(maxVolumeTextLength))
	strippedNameSchema   = schemaOf(typeIs("string", "null"), formatIs("name", strippedLength("name")))
	strippedDescription  = schemaOf(typeIs("string", "null"), formatIs("description", strippedLength("description")))
	availabilityZoneText = schemaOf(typeIs("string", "null"), minLength(1), maxLength(maxVolumeTextLength))

	extraSpecsSchema = schemaOf(typeIs("object"), patternProperties(metadataKeyPattern),
		noAdditionalProperties(nil, metadataKeyPattern))
	snapshotMetadataKeyPattern = schemaPattern{
		text:    "^[a-zA-Z0-9-_:. ]{1,255}$",
		pattern: regexp.MustCompile(`^[a-zA-Z0-9_:. -]{1,255}\n?$`),
		schema:  schemaOf(typeIs("string"), maxLength(maxVolumeTextLength)),
	}
	snapshotMetadataSchema = schemaOf(typeIs("object"), patternProperties(snapshotMetadataKeyPattern),
		noAdditionalProperties(nil, snapshotMetadataKeyPattern))
)

var (
	volumeCreateSchema     = volumeCreateBodySchema(false, false, false)
	volumeCreateV313Schema = volumeCreateBodySchema(true, false, false)
	volumeCreateV347Schema = volumeCreateBodySchema(true, true, false)
	volumeCreateV353Schema = volumeCreateBodySchema(true, true, true)

	volumeUpdateFields = []schemaProperty{
		property("name", strippedNameSchema),
		property("description", strippedDescription),
		property("display_name", strippedNameSchema),
		property("display_description", strippedDescription),
		property("metadata", extraSpecsSchema),
	}
	volumeUpdateSchema     = envelopeSchema("volume", closedObject(volumeUpdateFields))
	volumeUpdateV353Schema = envelopeSchema("volume", schemaOf(
		typeIs("object"),
		properties(volumeUpdateFields...),
		noAdditionalProperties([]string{"name", "description", "display_name", "display_description", "metadata"}),
		anyOfRequired("name", "description", "display_name", "display_description", "metadata"),
	))

	snapshotCreateSchema = envelopeSchema("snapshot", closedObject([]schemaProperty{
		property("name", zeroMinNameSchema),
		property("display_name", zeroMinNameSchema),
		property("description", descriptionSchema),
		property("volume_id", schemaOf(oneOf(uuidSchema, nullSchema))),
		property("force", booleanSchema),
		property("metadata", metadataAllowsNullSchema),
	}, required("volume_id")))

	snapshotUpdateSchema = envelopeSchema("snapshot", schemaOf(
		typeIs("object"),
		properties(
			property("name", zeroMinNameSchema),
			property("description", descriptionSchema),
			property("display_name", zeroMinNameSchema),
			property("display_description", descriptionSchema),
		),
		noAdditionalProperties([]string{"name", "description", "display_name", "display_description"}),
		anyOfRequired("name", "description", "display_name", "display_description"),
	))

	volumeMetadataSchema     = envelopeSchema("metadata", extraSpecsSchema)
	volumeMetadataItemSchema = envelopeSchema("meta",
		append(append(jsonSchema{}, extraSpecsSchema...), minProperties(1), maxProperties(1)))
	snapshotMetadataBodySchema = openEnvelopeSchema("metadata", snapshotMetadataSchema)
	snapshotMetadataItemSchema = openEnvelopeSchema("meta",
		append(append(jsonSchema{}, snapshotMetadataSchema...), minProperties(1), maxProperties(1)))

	transferCreateFields = []schemaProperty{
		property("volume_id", uuidSchema),
		property("name", schemaOf(oneOf(
			schemaOf(typeIs("string"), formatIs("name_skip_leading_trailing_spaces", trimmedName)),
			nullSchema,
		))),
	}
	transferCreateSchema     = actionSchema("transfer", closedObject(transferCreateFields, required("volume_id")))
	transferCreateV355Schema = actionSchema("transfer", closedObject(
		append(slices.Clone(transferCreateFields), property("no_snapshots", booleanSchema)), required("volume_id")))
	transferAcceptSchema = actionSchema("accept", closedObject([]schemaProperty{
		property("auth_key", schemaOf(typeIs("string", "integer"))),
	}, required("auth_key")))

	setBootableSchema = actionSchema("os-set_bootable", closedObject([]schemaProperty{
		property("bootable", booleanSchema),
	}, required("bootable")))
	retypeSchema = actionSchema("os-retype", closedObject([]schemaProperty{
		property("new_type", schemaOf(typeIs("string"))),
		property("migration_policy", schemaOf(typeIs("string", "null"),
			enumOf("['on-demand', 'never']", func(value *jsonValue) bool {
				return value.kind == kindString && (value.text == "on-demand" || value.text == "never")
			}))),
	}, required("new_type")))

	uploadImageSchema     = uploadImageBodySchema(false)
	uploadImageV31Schema  = uploadImageBodySchema(true)
	uploadDiskFormatsEnum = "['raw', 'vmdk', 'vdi', 'qcow2', 'vhd', 'vhdx', 'ploop']"
)

func uploadImageBodySchema(withParams bool) jsonSchema {
	fields := []schemaProperty{
		property("image_name", schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength))),
		property("force", booleanSchema),
		property("disk_format", schemaOf(typeIs("string"), enumOf(uploadDiskFormatsEnum, func(value *jsonValue) bool {
			return value.kind == kindString && slices.Contains(uploadDiskFormats, value.text)
		}))),
		property("container_format", optionalTextSchema),
	}
	if withParams {
		fields = append(fields,
			property("visibility", schemaOf(typeIs("string"), stringEnum(uploadVisibilities...))),
			property("protected", booleanSchema),
		)
	}
	return actionSchema("os-volume_upload_image", closedObject(fields, required("image_name")))
}

// schedulerHintsSchema is applied after the volume create schema, as Cinder's
// controller does. It leaves unknown hints alone.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/scheduler_hints.py#L23-L78
var schedulerHintsSchema = schemaOf(properties(property("OS-SCH-HNT:scheduler_hints", schemaOf(properties(
	property("local_to_instance", optionalUUIDSchema),
	property("different_host", hintedVolumesSchema),
	property("same_host", hintedVolumesSchema),
	property("query", schemaOf(typeIs("string", "object"))),
)))))

var hintedVolumesSchema = schemaOf(oneOf(uuidSchema, schemaOf(typeIs("array"), items(uuidSchema), uniqueItems())))

func volumeCreateBodySchema(withGroup, withBackup, strict bool) jsonSchema {
	fields := []schemaProperty{
		property("name", strippedNameSchema),
		property("description", strippedDescription),
		property("display_name", strippedNameSchema),
		property("display_description", strippedDescription),
		property("volume_type", zeroMinNameSchema),
		property("metadata", metadataAllowsNullSchema),
		property("snapshot_id", optionalUUIDSchema),
		property("source_volid", optionalUUIDSchema),
		property("consistencygroup_id", optionalUUIDSchema),
		property("size", nullableVolumeSizeSchema),
		property("availability_zone", availabilityZoneText),
		property("multiattach", optionalBoolSchema),
		property("image_id", zeroMinNameSchema),
		property("imageRef", zeroMinNameSchema),
	}
	if withGroup {
		fields = append(fields, property("group_id", zeroMinNameSchema))
	}
	if withBackup {
		fields = append(fields, property("backup_id", optionalUUIDSchema))
	}
	volume := schemaOf(typeIs("object"), properties(fields...))
	if strict {
		volume = closedObject(fields)
	}
	return schemaOf(
		typeIs("object"),
		properties(
			property("volume", volume),
			property("OS-SCH-HNT:scheduler_hints", schemaOf(typeIs("object", "null"))),
		),
		required("volume"),
		noAdditionalProperties([]string{"volume", "OS-SCH-HNT:scheduler_hints"}),
	)
}

func openEnvelopeSchema(key string, body jsonSchema) jsonSchema {
	return schemaOf(typeIs("object"), properties(property(key, body)), required(key))
}

func strippedLength(entity string) formatCheck {
	return func(node schemaNode) (bool, *schemaFault) {
		if node.value.kind != kindString || node.value.text == "" {
			return true, nil
		}
		length := utf8.RuneCountInString(pythontext.TrimSpace(node.value.text))
		if length > maxVolumeTextLength {
			return false, directFault("Invalid input received: " + entity + " has " + strconv.Itoa(length) +
				" characters, more than " + strconv.Itoa(maxVolumeTextLength) + ".")
		}
		return true, nil
	}
}

func trimmedName(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	length := utf8.RuneCountInString(pythontext.TrimSpace(node.value.text))
	return node.value.text != "" && length > 0 && length <= maxVolumeTextLength, nil
}

// qosSpecsName answers an invalid name as Cinder's format check does. Its
// exception replaces the schema message.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L150-L163
func qosSpecsName(node schemaNode) (bool, *schemaFault) {
	valid, _ := trimmedName(node)
	if valid {
		return true, nil
	}
	reason := "be greater than 255 characters"
	switch {
	case node.value.text == "":
		reason = "be None"
	case pythontext.TrimSpace(node.value.text) == "":
		reason = "be empty"
	}
	return false, directFault("An invalid 'name' value was provided. The 'name' can not " + reason + ".")
}

func checkRequestSchema(w http.ResponseWriter, data []byte, schema jsonSchema) bool {
	_, ok := checkSchemaBody(w, data, schema)
	return ok
}
