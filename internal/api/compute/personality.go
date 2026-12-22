package compute

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const personalityField = "personality"

// errIncompletePersonality marks an item without path or contents, which the
// schema accepts and Nova then fails to read.
var errIncompletePersonality = errors.New("personality item without path or contents")

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L499-L512
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/helpers.py#L42-L52
func parsePersonality(fields map[string]json.RawMessage) ([]appcompute.InjectedFile, error) {
	raw, ok := fields[personalityField]
	if !ok {
		return nil, nil
	}
	invalid := badCreateRequest("Invalid input for field 'personality'.")
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, invalid
	}
	files := make([]appcompute.InjectedFile, 0, len(items))
	incomplete := false
	for _, item := range items {
		values, err := readUniqueObject(item)
		if err != nil {
			return nil, invalid
		}
		var file appcompute.InjectedFile
		for key, value := range values {
			text, valid := jsonString(value)
			switch {
			case valid && key == "path":
				file.Path = text
			case valid && key == "contents":
				if _, err := base64.StdEncoding.DecodeString(text); err != nil {
					return nil, invalid
				}
				file.Contents = text
			default:
				return nil, invalid
			}
		}
		incomplete = incomplete || values["path"] == nil || values["contents"] == nil
		files = append(files, file)
	}
	if incomplete {
		return nil, errIncompletePersonality
	}
	return files, nil
}
