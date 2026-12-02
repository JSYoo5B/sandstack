package image

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

var imagePropertyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:-]*$`)

var imageReadOnlyProperties = map[string]bool{
	"created_at": true, "updated_at": true, "status": true, "checksum": true,
	"size": true, "virtual_size": true, "direct_url": true, "self": true,
	"file": true, "schema": true, "id": true, "os_hash_algo": true, "os_hash_value": true,
}

var imageImplementationProperties = map[string]bool{
	"base": true, "helper": true, "member": true, "image_id": true, "extra_properties": true,
	"delete": true, "deactivate": true, "reactivate": true, "set_data": true, "get_data": true,
}

type imagePatchPermissionError struct {
	name   string
	reason string
}

func (e *imagePatchPermissionError) Error() string {
	return "Attribute '" + e.name + "' is " + e.reason + "."
}

func parseImagePropertyPatch(op, path string, raw json.RawMessage) (app.ImageUpdate, error) {
	if !strings.HasPrefix(path, "/") || !imagePropertyName.MatchString(path[1:]) {
		return app.ImageUpdate{}, errImagePatch
	}
	name := path[1:]
	if imageReadOnlyProperties[name] {
		return app.ImageUpdate{}, &imagePatchPermissionError{name: name, reason: "read-only"}
	}
	if name == "location" || name == "deleted" || name == "deleted_at" || strings.HasPrefix(name, "os_glance") {
		return app.ImageUpdate{}, &imagePatchPermissionError{name: name, reason: "reserved"}
	}
	if strings.HasPrefix(name, "_") || imageImplementationProperties[name] {
		return app.ImageUpdate{}, errImagePatch
	}
	if _, core := imageSchema.Properties[name]; core || name == "locations" || name == "stores" {
		return app.ImageUpdate{}, errImagePatch
	}
	change := &app.PropertyChange{Name: name}
	switch op {
	case "add":
		change.Operation = app.PropertyAdd
	case "replace":
		change.Operation = app.PropertyReplace
	case "remove":
		change.Operation = app.PropertyRemove
		return app.ImageUpdate{Property: change}, nil
	}
	var value *string
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return app.ImageUpdate{}, errors.New("custom image property values must be strings")
	}
	change.Value = *value
	return app.ImageUpdate{Property: change}, nil
}
