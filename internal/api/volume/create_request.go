package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/jsonobject"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const maxVolumeTextLength = 255

var (
	errInvalidVolumeObject      = errors.New("expected one volume object with valid fields")
	errInvalidImageReference    = errors.New("Invalid image identifier or unable to access requested image.")
	errVolumeRequestNotComplied = errors.New("The server could not comply with the request since it is either " +
		"malformed or otherwise incorrect.")
)

// pythonFalsy lists the JSON values, as Python prints them, that Python treats as false.
var pythonFalsy = []string{"False", "0", "0.0", "-0.0", "{}", "[]"}

type createVolumeParams struct {
	name           string
	description    string
	named          bool
	described      bool
	snapshotID     string
	imageID        string
	emptyImageID   bool
	sourceVolumeID string
	backupID       string
	volumeType     string
	size           int
	metadata       map[string]string
	groupID        *string
	groupIDList    bool
	backupIDList   bool
	zone           string
	multiattach    bool
}

func parseCreateVolume(data []byte) (createVolumeParams, error) {
	if !utf8.Valid(data) {
		return createVolumeParams{}, errInvalidVolumeObject
	}
	envelope, err := readLastValueObject(data)
	if err != nil {
		return createVolumeParams{}, errInvalidVolumeObject
	}
	fields, err := readLastValueObject(envelope["volume"])
	if err != nil {
		return createVolumeParams{}, errInvalidVolumeObject
	}

	var params createVolumeParams
	var requestedZone *string
	var requestedSize *int
	var imageRef, imageID, sourceVolumeID, backupID, groupID, consistencyGroupID, displayName, displayDescription *string
	var multiattach json.RawMessage
	for field, value := range fields {
		var target any
		if bytes.Equal(value, []byte("null")) {
			continue
		}
		switch field {
		case "size":
			requestedSize, err = parseVolumeSize("size", value, nullableVolumeSizeSchema)
			if err != nil {
				return createVolumeParams{}, err
			}
			continue
		case "snapshot_id":
			target = &params.snapshotID
		case "imageRef":
			target = &imageRef
		case "image_id":
			target = &imageID
		case "source_volid":
			target = &sourceVolumeID
		case "backup_id":
			// Below 3.47 the schema has no backup_id, so Cinder uses any value that is not empty.
			if isScalarList(value) {
				params.backupIDList = true
				continue
			}
			if value[0] != '"' {
				if text := pythonText(value); !slices.Contains(pythonFalsy, text) {
					if value[0] == '{' || value[0] == '[' {
						return createVolumeParams{}, errInvalidVolumeObject
					}
					backupID = &text
				}
				continue
			}
			target = &backupID
		case "name":
			target = &params.name
		case "description":
			target = &params.description
		case "volume_type":
			target = &params.volumeType
		case "group_id":
			// Below 3.13 the schema has no group_id, so Cinder looks up a number or boolean as it is.
			if isScalarList(value) {
				params.groupIDList = true
				continue
			}
			if value[0] != '"' && value[0] != '{' && value[0] != '[' {
				text := pythonText(value)
				groupID = &text
				continue
			}
			target = &groupID
		case "consistencygroup_id":
			target = &consistencyGroupID
		case "availability_zone":
			target = &requestedZone
		case "display_name":
			target = &displayName
		case "display_description":
			target = &displayDescription
		case "multiattach":
			multiattach = value
			continue
		case "metadata":
			params.metadata, err = parseMetadataValues(value, cinderMetadataKey)
			if err != nil {
				return createVolumeParams{}, err
			}
			continue
		default:
			continue
		}
		if err := json.Unmarshal(value, target); err != nil {
			return createVolumeParams{}, errInvalidVolumeObject
		}
	}
	if fields["name"] == nil && displayName != nil {
		params.name = *displayName
	}
	if fields["description"] == nil && displayDescription != nil {
		params.description = *displayDescription
	}
	params.named = givesText(fields, "name", "display_name")
	params.described = givesText(fields, "description", "display_description")
	if fields["image_id"] != nil {
		imageRef = imageID
	}
	if imageRef != nil {
		params.imageID, params.emptyImageID = *imageRef, *imageRef == ""
	}
	params.multiattach, _ = parseCinderBoolean(multiattach)
	if sourceVolumeID != nil {
		params.sourceVolumeID = *sourceVolumeID
	}
	if backupID != nil {
		params.backupID = *backupID
	}
	if requestedSize != nil {
		params.size = *requestedSize
	}
	if requestedZone != nil {
		params.zone = *requestedZone
	}
	params.name = pythontext.TrimSpace(params.name)
	params.description = pythontext.TrimSpace(params.description)
	params.groupID = consistencyGroupID
	if params.groupID == nil {
		params.groupID = groupID
	}
	return params, nil
}

// isScalarList reports a list of two or more plain values, which every database
// refuses to compare with an ID. Drivers differ on shorter and nested lists.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7423-L7433
func isScalarList(value json.RawMessage) bool {
	var items []json.RawMessage
	return value[0] == '[' && json.Unmarshal(value, &items) == nil && len(items) > 1 &&
		!slices.ContainsFunc(items, func(item json.RawMessage) bool { return item[0] == '[' || item[0] == '{' })
}

func readLastValueObject(data []byte) (map[string]json.RawMessage, error) {
	fields, ok := jsonobject.Read(data)
	if !ok {
		return nil, errInvalidVolumeObject
	}
	return fields, nil
}

func givesText(fields map[string]json.RawMessage, key, alias string) bool {
	value, present := fields[key]
	if !present {
		value, present = fields[alias]
	}
	return present && !bytes.Equal(value, []byte("null"))
}
