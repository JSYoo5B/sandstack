package volume

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	groupStatuses = []string{
		"error", "available", "creating", "deleting", "deleted", "updating", "in-use", "error_deleting",
	}
	groupSnapshotStatuses = []string{
		"error", "available", "creating", "deleting", "deleted", "updating", "error_deleting",
	}
)

var (
	actionObjectSchema = schemaOf(typeIs("object"))

	groupSpecKeyPattern = schemaPattern{
		text:    "^[a-zA-Z0-9-_:.]{1,255}$",
		pattern: regexp.MustCompile(`^[a-zA-Z0-9_:.-]{1,255}\n?$`),
		schema:  schemaOf(typeIs("string", "null"), maxLength(maxVolumeTextLength)),
	}
	groupSpecsSchema = schemaOf(typeIs("object"), patternProperties(groupSpecKeyPattern),
		noAdditionalProperties(nil, groupSpecKeyPattern))
)

var (
	groupTypeCreateSchema = envelopeSchema("group_type", closedObject([]schemaProperty{
		property("name", nameSchema),
		property("description", optionalTextSchema),
		property("is_public", booleanSchema),
		property("group_specs", metadataAllowsNullSchema),
	}, required("name")))
	groupTypeUpdateSchema = envelopeSchema("group_type", closedObject([]schemaProperty{
		property("name", optionalTextSchema),
		property("description", optionalTextSchema),
		property("is_public", booleanSchema),
	}))
	groupSpecsCreateSchema = envelopeSchema("group_specs", groupSpecsSchema)
	groupSpecUpdateSchema  = append(slices.Clone(groupSpecsSchema), minProperties(1), maxProperties(1))

	groupCreateSchema = actionSchema("group", closedObject([]schemaProperty{
		property("description", optionalTextSchema),
		property("group_type", schemaOf(typeIs("string"), formatIs("group_type", checkGroupTypeFormat))),
		property("name", optionalTextSchema),
		property("volume_types", schemaOf(typeIs("array"), minItems(1),
			items(schemaOf(typeIs("string"), maxLength(maxVolumeTextLength))), uniqueItems())),
		property("availability_zone", schemaOf(typeIs("string", "null"),
			formatIs("availability_zone", checkAvailabilityZoneFormat))),
	}, required("group_type", "volume_types")))
	groupCreateFromSourceSchema = actionSchema("create-from-src", closedObject([]schemaProperty{
		property("description", optionalTextSchema),
		property("name", optionalTextSchema),
		property("source_group_id", uuidSchema),
		property("group_snapshot_id", uuidSchema),
	}, oneOfRequired("group_snapshot_id", "source_group_id")))
	groupUpdateSchema = actionSchema("group", closedObject([]schemaProperty{
		property("description", optionalTextSchema),
		property("name", optionalTextSchema),
		property("add_volumes", optionalTextSchema),
		property("remove_volumes", optionalTextSchema),
	}, anyOfRequired("name", "description", "add_volumes", "remove_volumes")))
	groupDeleteSchema = actionSchema("delete", closedObject([]schemaProperty{
		property("delete-volumes", booleanSchema),
	}))
	groupResetStatusSchema = actionSchema("reset_status", closedObject([]schemaProperty{
		property("status", schemaOf(typeIs("string"), formatIs("group_status", checkGroupStatusFormat))),
	}, required("status")))
	groupFailoverSchema = actionSchema("failover_replication", closedObject([]schemaProperty{
		property("allow_attached_volume", booleanSchema),
		property("secondary_backend_id", optionalTextSchema),
	}))

	groupSnapshotCreateSchema = envelopeSchema("group_snapshot", closedObject([]schemaProperty{
		property("group_id", uuidSchema),
		property("name", optionalTextSchema),
		property("description", optionalTextSchema),
	}, required("group_id")))
	groupSnapshotResetStatusSchema = envelopeSchema("reset_status", closedObject([]schemaProperty{
		property("status", schemaOf(typeIs("string"),
			formatIs("group_snapshot_status", checkGroupSnapshotStatusFormat))),
	}, required("status")))
)

func checkGroupTypeFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	length := utf8.RuneCountInString(pythontext.TrimSpace(node.value.text))
	return node.value.text != "" && length >= 1 && length <= maxVolumeTextLength, nil
}

func checkAvailabilityZoneFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	if node.value.text == "" {
		return false, directFault("The 'availability_zone' can not be None.")
	}
	length := utf8.RuneCountInString(pythontext.TrimSpace(node.value.text))
	switch {
	case length < 1:
		return false, directFault("Invalid input received: availability_zone has 0 characters, less than 1.")
	case length > maxVolumeTextLength:
		return false, directFault("Invalid input received: availability_zone has " + strconv.Itoa(length) +
			" characters, more than 255.")
	}
	return true, nil
}

func checkGroupStatusFormat(node schemaNode) (bool, *schemaFault) {
	return checkStatusFormat(node, "Invalid Group Status: ",
		"Group status: %s is invalid, valid status are: "+pythonTuple(groupStatuses)+".")
}

func checkGroupSnapshotStatusFormat(node schemaNode) (bool, *schemaFault) {
	return checkStatusFormat(node, "Invalid GroupSnapshot Status: ",
		"Group snapshot status: %s is invalid, valid statuses are: "+pythonTuple(groupSnapshotStatuses)+".")
}

func checkStatusFormat(node schemaNode, prefix, invalid string) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	if pythontext.TrimSpace(node.value.text) == "" {
		return false, directFault(prefix + "The 'status' can not be empty.")
	}
	if !slices.Contains(groupSnapshotStatuses, strings.ToLower(node.value.text)) {
		return false, directFault(prefix + strings.Replace(invalid, "%s", node.value.text, 1))
	}
	return true, nil
}

func pythonTuple(values []string) string {
	return "(" + quotedList(values) + ")"
}

var (
	consistencyGroupCreateSchema = openEnvelopeSchema("consistencygroup", openObject([]schemaProperty{
		property("name", optionalTextSchema),
		property("description", optionalTextSchema),
	}, required("volume_types")))
	consistencyGroupFromSourceSchema = openEnvelopeSchema("consistencygroup-from-src", openObject([]schemaProperty{
		property("name", optionalTextSchema),
		property("description", optionalTextSchema),
		property("cgsnapshot_id", schemaOf(typeIs("string"))),
		property("source_cgid", schemaOf(typeIs("string"))),
	}))
	consistencyGroupUpdateSchema = openEnvelopeSchema("consistencygroup", openObject([]schemaProperty{
		property("name", optionalTextSchema),
		property("description", optionalTextSchema),
		property("add_volumes", schemaOf(typeIs("string", "null"))),
		property("remove_volumes", schemaOf(typeIs("string", "null"))),
	}))
	consistencyGroupDeleteSchema = schemaOf(oneOf(
		openEnvelopeSchema("consistencygroup", openObject([]schemaProperty{property("force", booleanSchema)})),
		schemaOf(typeIs("object"), noAdditionalProperties(nil)),
		schemaOf(typeIs("null")),
	))
	cgsnapshotCreateSchema = openEnvelopeSchema("cgsnapshot", openObject([]schemaProperty{
		property("consistencygroup_id", schemaOf(typeIs("string"))),
		property("name", schemaOf(typeIs("string"))),
		property("description", schemaOf(typeIs("string"))),
	}, required("consistencygroup_id")))
)

func openObject(props []schemaProperty, rules ...schemaKeyword) jsonSchema {
	return append(schemaOf(typeIs("object"), properties(props...)), rules...)
}
