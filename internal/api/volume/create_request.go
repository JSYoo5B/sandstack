package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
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
	resourceUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
)

type createVolumeParams struct {
	name           string
	description    string
	named          bool
	described      bool
	snapshotID     string
	imageID        string
	sourceVolumeID string
	backupID       string
	volumeType     string
	size           int
	metadata       map[string]string
	groupID        *string
	zone           string
	multiattach    bool
}

func parseCreateVolume(data []byte, version Version) (createVolumeParams, error) {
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
			if !version.AtLeast(3, 47) {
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
	complete := func(params createVolumeParams) (createVolumeParams, error) {
		if fields["image_id"] != nil {
			imageRef = imageID
		}
		if imageRef != nil {
			if *imageRef == "" {
				return createVolumeParams{}, errInvalidImageReference
			}
			params.imageID = *imageRef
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
		return params, nil
	}
	completed, err := complete(params)
	if consistencyGroupID == nil && groupID == nil {
		return completed, err
	}
	if err == nil {
		params = completed
	}
	return groupedVolumeParams(params, sourceVolumeID, consistencyGroupID, groupID)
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
