package image

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	imagePatchType       = "application/openstack-images-v2.1-json-patch"
	legacyImagePatchType = "application/openstack-images-v2.0-json-patch"
)

var (
	imagePatchTypes      = legacyImagePatchType + ", " + imagePatchType
	imagePatchOperations = []string{"add", "remove", "replace"}

	// The order decides nothing: a path root matches at most one list.
	readOnlyPatchAttributes = []string{
		"created_at", "updated_at", "status", "checksum", "size", "virtual_size", "direct_url", "self",
		"file", "schema", "id", "os_hash_algo", "os_hash_value",
	}
	encryptionAttributes = []string{
		"os_encrypt_key_id", "os_encrypt_format", "os_encrypt_key_deletion_policy",
		"cinder_encryption_key_id", "cinder_encryption_key_deletion_policy",
	}
	imageCoreAttributes = []string{
		"name", "visibility", "min_disk", "min_ram", "protected", "owner", "disk_format",
		"container_format", "os_hidden", "tags",
	}

	adjacentSlashes  = regexp.MustCompile(`/[\t\n\v\f\r ]*?/`)
	unknownEscape    = regexp.MustCompile(`~[^01]`)
	errPatchBody     = errors.New("Body expected in request.")
	errPatchJSON     = errors.New("Malformed JSON in request body.")
	errPatchBodyType = errors.New("Unexpected body type. Expected list/dict.")
	errPatchArray    = errors.New("Request body must be a JSON array of operation objects.")
	errPatchObject   = errors.New("Operations must be JSON objects.")
	errImagePatch    = errors.New("The image attribute cannot be changed by this operation.")
	errImageLocation = errors.New(
		"Provided object does not match schema 'image': a location requires a url and metadata")
)

type imagePatchForbiddenError struct{ message string }

func (e *imagePatchForbiddenError) Error() string { return e.message }

// imagePatchDetailError is a refusal that Glance reports below the status
// explanation instead of as the explanation.
type imagePatchDetailError struct {
	conflict bool
	message  string
}

func (e *imagePatchDetailError) Error() string { return e.message }

type imagePatchOperation struct {
	op    string
	path  []string
	value json.RawMessage
}

// parseImagePatch validates every operation before any of them applies.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1647-L1779
func parseImagePatch(data []byte, mediaType string) ([]app.ImageUpdate, error) {
	if len(data) == 0 {
		return nil, errPatchBody
	}
	var body any
	if !utf8.Valid(data) || json.Unmarshal(data, &body) != nil {
		return nil, errPatchJSON
	}
	switch body.(type) {
	case []any:
	case map[string]any:
		return nil, errPatchArray
	default:
		return nil, errPatchBodyType
	}
	var operations []json.RawMessage
	if err := json.Unmarshal(data, &operations); err != nil {
		return nil, errPatchJSON
	}
	legacy := mediaType == legacyImagePatchType
	changes := make([]app.ImageUpdate, 0, len(operations))
	for _, raw := range operations {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return nil, errPatchObject
		}
		operation, err := readImagePatchOperation(fields, legacy)
		if err != nil {
			return nil, err
		}
		change, err := describeImagePatch(operation, legacy)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func readImagePatchOperation(fields map[string]json.RawMessage, legacy bool) (imagePatchOperation, error) {
	var operation imagePatchOperation
	var pointer json.RawMessage
	available := strings.Join(imagePatchOperations, ", ")
	if legacy {
		for _, name := range imagePatchOperations {
			raw, found := fields[name]
			if !found {
				continue
			}
			if operation.op != "" {
				return operation, errors.New(
					`Operation objects must contain only one member named "add", "remove", or "replace".`)
			}
			operation.op, pointer = name, raw
		}
		if operation.op == "" {
			return operation, errors.New(
				`Operation objects must contain exactly one member named "add", "remove", or "replace".`)
		}
	} else {
		raw, found := fields["op"]
		value, err := decodeImageValue(raw)
		if !found || (err == nil && value == nil) {
			return operation, errors.New("Unable to find `op` in JSON Schema change. " +
				"It must be one of the following: " + available + ".")
		}
		name, ok := value.(string)
		if !ok {
			name = pythonValueRepr(value)
		}
		if !ok || !slices.Contains(imagePatchOperations, name) {
			return operation, errors.New("Invalid operation: `" + name + "`. It must be one of the following: " +
				available + ".")
		}
		operation.op = name
		if pointer, found = fields["path"]; !found {
			return operation, errors.New("Unable to find 'path' in JSON Schema change")
		}
	}
	var text *string
	if json.Unmarshal(pointer, &text) != nil || text == nil {
		return operation, errImagePatch
	}
	path, err := decodeImagePointer(*text)
	if err != nil {
		return operation, err
	}
	operation.path = path

	depth := 1
	if path[0] == "locations" && operation.op != "replace" {
		depth = 2
	}
	if len(path) != depth {
		return operation, errors.New("Invalid JSON pointer for this resource: '/" + strings.Join(path, "/") + "'")
	}
	if operation.op != "remove" {
		value, found := fields["value"]
		if !found {
			return operation, errors.New(`Operation "` + operation.op + `" requires a member named "value".`)
		}
		operation.value = value
	}
	return operation, nil
}

func decodeImagePointer(pointer string) ([]string, error) {
	refuse := func(reason string) ([]string, error) {
		return nil, errors.New("Pointer `" + pointer + "` " + reason)
	}
	switch {
	case !strings.HasPrefix(pointer, "/"):
		return refuse(`does not start with "/".`)
	case adjacentSlashes.MatchString(pointer[1:]):
		return refuse(`contains adjacent "/".`)
	case len(pointer) > 1 && strings.HasSuffix(pointer, "/"):
		return refuse(`end with "/".`)
	case strings.TrimSpace(pointer[1:]) == "/":
		return refuse("does not contains valid token.")
	case unknownEscape.MatchString(pointer) || strings.HasSuffix(pointer, "~"):
		return refuse(`contains "~" not part of a recognized escape sequence.`)
	}
	parts := strings.Split(strings.TrimLeft(pointer, "/"), "/")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~"))
	}
	return parts, nil
}

func describeImagePatch(operation imagePatchOperation, legacy bool) (app.ImageUpdate, error) {
	name := operation.path[0]
	switch {
	case slices.Contains(readOnlyPatchAttributes, name):
		return app.ImageUpdate{}, &imagePatchPermissionError{name: name, reason: "read-only"}
	case slices.Contains(reservedProperties, name) || strings.HasPrefix(name, reservedNamespace):
		return app.ImageUpdate{}, &imagePatchPermissionError{name: name, reason: "reserved"}
	case slices.Contains(encryptionAttributes, name):
		return app.ImageUpdate{}, &imagePatchForbiddenError{"Attribute '" + name +
			"' of an encrypted image cannot be changed after image creation."}
	}
	if name == "locations" {
		return describeLocationPatch(operation)
	}
	core := slices.Contains(imageCoreAttributes, name)
	if !core && (strings.HasPrefix(name, "_") || imageImplementationProperties[name]) {
		return app.ImageUpdate{}, errImagePatch
	}
	if operation.op == "remove" {
		if core {
			return app.ImageUpdate{
				Refusal:     &imagePatchDetailError{message: "Property " + name + " may not be removed."},
				RefusalRule: "modify_image",
			}, nil
		}
		return app.ImageUpdate{Property: &app.PropertyChange{Operation: app.PropertyRemove, Name: name}}, nil
	}

	value, err := decodeImageValue(operation.value)
	if err != nil {
		return app.ImageUpdate{}, errPatchJSON
	}
	added := operation.op == "add"
	if core {
		change, err := describeCorePatch(name, value, operation.value)
		if err != nil {
			return app.ImageUpdate{}, err
		}
		change.Added = added
		if added && legacy {
			change.Refusal = &imagePatchDetailError{conflict: true, message: "Property " + name + " already present."}
			change.RefusalRule = "modify_image"
		}
		return change, nil
	}

	if err := validateImageProperty(name, value); err != nil {
		return app.ImageUpdate{}, err
	}
	property := &app.PropertyChange{Operation: app.PropertyReplace, Name: name}
	text, isText := value.(string)
	property.Value, property.Null = text, !isText
	switch {
	case added && legacy:
		property.Operation = app.PropertyCreate
	case added:
		property.Operation = app.PropertyAdd
	}
	return app.ImageUpdate{Added: added, Property: property}, nil
}

// describeLocationPatch refuses every location change, as a deployment that
// hides locations does.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1291-L1366
func describeLocationPatch(operation imagePatchOperation) (app.ImageUpdate, error) {
	refuse := func(verb, rule string) app.ImageUpdate {
		return app.ImageUpdate{
			Refusal: &imagePatchForbiddenError{
				"It's not allowed to " + verb + " locations if locations are invisible."},
			RefusalRule: rule,
		}
	}
	if operation.op == "remove" {
		return refuse("remove", "delete_image_location"), nil
	}
	value, err := decodeImageValue(operation.value)
	if err != nil {
		return app.ImageUpdate{}, errPatchJSON
	}
	entries := []any{value}
	if operation.op == "replace" {
		list, ok := value.([]any)
		if !ok {
			return app.ImageUpdate{}, errImageLocation
		}
		entries = list
	}
	for _, entry := range entries {
		location, ok := entry.(orderedObject)
		if !ok {
			return app.ImageUpdate{}, errImageLocation
		}
		address, _ := location.lookup("url")
		metadata, _ := location.lookup("metadata")
		url, hasURL := address.(string)
		if _, ok := metadata.(orderedObject); !ok || !hasURL || utf8.RuneCountInString(url) > 255 {
			return app.ImageUpdate{}, errImageLocation
		}
	}
	switch {
	case operation.op == "add":
		return refuse("add", "set_image_location"), nil
	case len(entries) == 0:
		return app.ImageUpdate{Refusal: &imagePatchDetailError{message: "Cannot set locations to empty list."}}, nil
	}
	return refuse("update", "set_image_location"), nil
}

func describeCorePatch(name string, value any, raw json.RawMessage) (app.ImageUpdate, error) {
	switch name {
	case "container_format", "disk_format":
		format, err := parseImageFormatUpdate(raw, name)
		if name == "container_format" {
			return app.ImageUpdate{ContainerFormat: format}, err
		}
		return app.ImageUpdate{DiskFormat: format}, err
	case "min_disk", "min_ram":
		if value == nil {
			return app.ImageUpdate{}, validateImageProperty(name, value)
		}
		minimum, err := parseImageMinimumUpdate(raw, name)
		if name == "min_disk" {
			return app.ImageUpdate{MinDiskGiB: minimum}, err
		}
		return app.ImageUpdate{MinRAMMiB: minimum}, err
	}
	if name == "tags" {
		tags, err := validateImageTags(value)
		return app.ImageUpdate{Tags: tags}, err
	}
	if err := validateImageProperty(name, value); err != nil {
		return app.ImageUpdate{}, err
	}
	text, _ := value.(string)
	flag, _ := value.(bool)
	switch name {
	case "name":
		return app.ImageUpdate{Name: &text, NameNull: value == nil}, nil
	case "visibility":
		return app.ImageUpdate{Visibility: &text}, nil
	case "protected":
		return app.ImageUpdate{Protected: &flag}, nil
	case "os_hidden":
		return app.ImageUpdate{Hidden: &flag}, nil
	case "owner":
		if value == nil {
			return app.ImageUpdate{Owner: &app.Owner{Null: true}}, nil
		}
		return app.ImageUpdate{Owner: &app.Owner{ProjectID: text}}, nil
	}
	return app.ImageUpdate{}, errImagePatch
}
