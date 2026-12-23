package volume

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	backupDescriptionSchema = append(append(jsonSchema{}, optionalTextSchema...), printableText)

	backupCreateSchema     = backupCreateBodySchema(false, false)
	backupCreateV343Schema = backupCreateBodySchema(true, false)
	backupCreateV351Schema = backupCreateBodySchema(true, true)

	backupRestoreSchema = envelopeSchema("restore", schemaOf(
		typeIs("object", "null"),
		properties(
			property("name", zeroMinNameSchema),
			property("volume_id", optionalUUIDSchema),
		),
		noAdditionalProperties([]string{"name", "volume_id"}),
	))
)

func backupCreateBodySchema(withMetadata, withZone bool) jsonSchema {
	fields := []schemaProperty{
		property("volume_id", uuidSchema),
		property("container", optionalTextSchema),
		property("description", backupDescriptionSchema),
		property("incremental", booleanSchema),
		property("force", booleanSchema),
		property("name", zeroMinNameSchema),
		property("snapshot_id", optionalUUIDSchema),
	}
	if withMetadata {
		fields = append(fields, property(backupMetadataField, metadataAllowsNullSchema))
	}
	if withZone {
		fields = append(fields, property("availability_zone", optionalTextSchema))
	}
	return envelopeSchema("backup", closedObject(fields, required("volume_id")))
}

func printableText(node schemaNode) *schemaFault {
	if node.value.kind != kindString || !strings.ContainsFunc(node.value.text, isOutsideCinderPrintable) {
		return nil
	}
	return node.fault(node.repr() + " does not match the printable character pattern")
}

type createBackupParams struct {
	volumeID string
	options  app.BackupCreateOptions
}

func backupCreateRequestSchema(version Version) jsonSchema {
	switch {
	case version.AtLeast(3, 51):
		return backupCreateV351Schema
	case version.AtLeast(3, 43):
		return backupCreateV343Schema
	default:
		return backupCreateSchema
	}
}

func parseCreateBackup(data []byte) createBackupParams {
	var request struct {
		Backup struct {
			VolumeID         string          `json:"volume_id"`
			SnapshotID       string          `json:"snapshot_id"`
			Name             *string         `json:"name"`
			Description      *string         `json:"description"`
			Container        *string         `json:"container"`
			Incremental      json.RawMessage `json:"incremental"`
			Force            json.RawMessage `json:"force"`
			Metadata         json.RawMessage `json:"metadata"`
			AvailabilityZone string          `json:"availability_zone"`
		} `json:"backup"`
	}
	_ = json.Unmarshal(data, &request)
	backup := request.Backup
	params := createBackupParams{volumeID: backup.VolumeID, options: app.BackupCreateOptions{
		SnapshotID:       backup.SnapshotID,
		Name:             trimText(backup.Name),
		Description:      trimText(backup.Description),
		Container:        backup.Container,
		AvailabilityZone: backup.AvailabilityZone,
	}}
	params.options.Incremental, _ = parseCinderBoolean(backup.Incremental)
	params.options.Force, _ = parseCinderBoolean(backup.Force)
	if backup.Metadata != nil {
		params.options.Metadata, _ = parseBackupMetadata(backup.Metadata, true)
	}
	return params
}

type restoreParams struct {
	volumeID string
	name     *string
}

func parseRestore(data []byte) (restoreParams, bool) {
	var request struct {
		Restore *struct {
			VolumeID string  `json:"volume_id"`
			Name     *string `json:"name"`
		} `json:"restore"`
	}
	_ = json.Unmarshal(data, &request)
	if request.Restore == nil {
		return restoreParams{}, false
	}
	return restoreParams{volumeID: request.Restore.VolumeID, name: request.Restore.Name}, true
}

var errInvalidEnvelope = errors.New("expected one object in a single-key body")

func readEnvelope(data []byte, key string) (map[string]json.RawMessage, error) {
	if !utf8.Valid(data) {
		return nil, errInvalidEnvelope
	}
	envelope, err := readLastValueObject(data)
	if err != nil || len(envelope) != 1 {
		return nil, errInvalidEnvelope
	}
	return readLastValueObject(envelope[key])
}

func trimText(text *string) *string {
	if text == nil {
		return nil
	}
	trimmed := pythontext.TrimSpace(*text)
	return &trimmed
}
