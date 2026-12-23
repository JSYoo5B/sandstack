package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var errInvalidSnapshotObject = errors.New("expected one snapshot object with valid fields")

type createSnapshotParams struct {
	volumeID    string
	name        string
	description string
	named       bool
	described   bool
	force       bool
	forceSet    bool
	metadata    map[string]string
}

func parseCreateSnapshot(data []byte) (createSnapshotParams, error) {
	if !utf8.Valid(data) {
		return createSnapshotParams{}, errInvalidSnapshotObject
	}
	envelope, err := readLastValueObject(data)
	if err != nil || len(envelope) != 1 {
		return createSnapshotParams{}, errInvalidSnapshotObject
	}
	fields, err := readLastValueObject(envelope["snapshot"])
	if err != nil {
		return createSnapshotParams{}, errInvalidSnapshotObject
	}

	var params createSnapshotParams
	var displayName string
	params.volumeID = "None"
	for field, value := range fields {
		var target *string
		switch field {
		case "volume_id":
			target = &params.volumeID
		case "name":
			target = &params.name
		case "display_name":
			target = &displayName
		case "description":
			target = &params.description
		case "force":
			force, ok := parseCinderBoolean(value)
			if !ok {
				return createSnapshotParams{}, errInvalidSnapshotObject
			}
			params.force, params.forceSet = force, true
			continue
		case "metadata":
			if bytes.Equal(value, []byte("null")) {
				continue
			}
			params.metadata, err = parseMetadataValues(value, cinderMetadataKey)
			if err != nil {
				return createSnapshotParams{}, err
			}
			continue
		default:
			return createSnapshotParams{}, errInvalidSnapshotObject
		}
		if err := json.Unmarshal(value, target); err != nil {
			return createSnapshotParams{}, errInvalidSnapshotObject
		}
	}
	if fields["name"] == nil {
		params.name = displayName
	}
	params.named = givesText(fields, "name", "display_name")
	params.described = givesText(fields, "description", "description")
	params.name = pythontext.TrimSpace(params.name)
	params.description = pythontext.TrimSpace(params.description)
	return params, nil
}
