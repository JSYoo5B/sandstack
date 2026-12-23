package image

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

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
	errImageBody     = errors.New("Body expected in request.")
	errImageJSON     = errors.New("Malformed JSON in request body.")
	errImageBodyType = errors.New("Unexpected body type. Expected list/dict.")
	errPatchArray    = errors.New("Request body must be a JSON array of operation objects.")
	errPatchObject   = errors.New("Operations must be JSON objects.")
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

// imagePatchValueError is a value Glance refuses when it sets the attribute.
type imagePatchValueError struct{ err error }

func (e *imagePatchValueError) Error() string { return e.err.Error() }

type imagePatchOperation struct {
	op    string
	path  []string
	value json.RawMessage
}

// parseImagePatch validates every operation before any of them applies.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1647-L1779
func parseImagePatch(data []byte, mediaType string) ([]app.ImageUpdate, error) {
	body, err := decodeImageBody(data)
	if err != nil {
		return nil, err
	}
	if _, object := body.(map[string]any); object {
		return nil, errPatchArray
	}
	var operations []json.RawMessage
	if err := json.Unmarshal(data, &operations); err != nil {
		return nil, errImageJSON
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
		return operation, errImageServer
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
	implementation := imageImplementationAttributes[name]
	if operation.op == "remove" {
		if core || implementation {
			return app.ImageUpdate{
				Refusal:     &imagePatchDetailError{message: "Property " + name + " may not be removed."},
				RefusalRule: "modify_image",
			}, nil
		}
		return app.ImageUpdate{Property: &app.PropertyChange{Operation: app.PropertyRemove, Name: name}}, nil
	}

	value, err := decodeImageValue(operation.value)
	if err != nil {
		return app.ImageUpdate{}, errImageJSON
	}
	added := operation.op == "add"
	if implementation {
		return describeImplementationPatch(name, value, added && legacy)
	}
	if core {
		change, err := describeCorePatch(name, value, operation.value)
		if err != nil {
			return app.ImageUpdate{}, err
		}
		change.Added = added
		if added && legacy {
			change.Refusal = presentImageProperty(name)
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

func presentImageProperty(name string) error {
	return &imagePatchDetailError{conflict: true, message: "Property " + name + " already present."}
}

// describeImplementationPatch covers names that are attributes of the Glance
// image object. Setting one stores no property, and some break the save.
func describeImplementationPatch(name string, value any, present bool) (app.ImageUpdate, error) {
	if err := validateImageProperty(name, value); err != nil {
		return app.ImageUpdate{}, err
	}
	change := app.ImageUpdate{Added: true}
	switch {
	case present:
		change.Refusal = presentImageProperty(name)
	case name == "base" || name == "image_id" || name == "extra_properties" ||
		name == "__class__" || name == "__dict__":
		change.Refusal = errImageServer
	default:
		return change, nil
	}
	change.RefusalRule = "modify_image"
	return change, nil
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
		return app.ImageUpdate{}, errImageJSON
	}
	if operation.op == "add" {
		value = []any{value}
	}
	if err := validateImageLocations(value); err != nil {
		return app.ImageUpdate{}, err
	}
	entries := value.([]any)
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
		minimum, err := parseImageMinimumUpdate(raw, name)
		switch {
		case errors.Is(err, errImageMinimum):
			if invalid := validateImageProperty(name, value); invalid != nil {
				err = invalid
			}
			return app.ImageUpdate{}, err
		case err != nil:
			return app.ImageUpdate{Refusal: &imagePatchValueError{err}, RefusalRule: "modify_image"}, nil
		}
		if name == "min_disk" {
			return app.ImageUpdate{MinDiskGiB: minimum}, nil
		}
		return app.ImageUpdate{MinRAMMiB: minimum}, nil
	}
	if name == "tags" {
		tags, err := imageTagList(value)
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
	return app.ImageUpdate{}, errImageServer
}
