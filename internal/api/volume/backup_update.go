package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	backupUpdateField   = "backup"
	backupMetadataField = "metadata"
	malformedBodyText   = "Malformed request body"
)

var errBackupUpdateServerFault = errors.New("backup update body is null")

type orderedField struct {
	key   string
	value json.RawMessage
}

func (h handler) updateBackup(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "backup")
	if !ok {
		return
	}
	changes, err := parseUpdateBackup(data, volumeVersion(r))
	if errors.Is(err, errBackupUpdateServerFault) {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	backupID := pathParam(r, "backupID")
	backup, err := h.service.UpdateBackup(projectID, backupID, changes)
	switch {
	case errors.Is(err, app.ErrBackupNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Backup "+backupID+" could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to update the backup.")
	default:
		writeJSON(w, http.StatusOK, struct {
			Backup backupSummaryBody `json:"backup"`
		}{Backup: h.describeBackupSummary(r, backup)})
	}
}

func parseUpdateBackup(data []byte, version Version) (app.BackupUpdate, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return app.BackupUpdate{}, errors.New(malformedBodyText)
	}
	top, isObject := readOrderedObject(data)
	if !isObject {
		return app.BackupUpdate{}, errors.New(pythonRepr(data) + " is not of type 'object'")
	}
	raw, present := lookupField(top, backupUpdateField)
	if !present {
		return app.BackupUpdate{}, errors.New("'" + backupUpdateField + "' is a required property")
	}
	if isJSONNull(raw) {
		return app.BackupUpdate{}, errBackupUpdateServerFault
	}
	fields, isObject := readOrderedObject(raw)
	if !isObject {
		return app.BackupUpdate{}, errors.New(invalidActionInput(backupUpdateField, raw,
			pythonRepr(raw)+" is not of type 'object', 'null'"))
	}
	allowed := []string{"name", "description"}
	if version.AtLeast(3, 43) {
		allowed = append(allowed, backupMetadataField)
	}

	var changes app.BackupUpdate
	for _, field := range allowed {
		value, present := lookupField(fields, field)
		if !present {
			continue
		}
		switch field {
		case backupMetadataField:
			metadata, message := parseBackupMetadata(value, false)
			if message != "" {
				return app.BackupUpdate{}, errors.New(message)
			}
			changes.Metadata = metadata
		default:
			text, message := parseBackupText(field, value)
			if message != "" {
				return app.BackupUpdate{}, errors.New(message)
			}
			if field == "name" {
				changes.Name = text
			} else {
				changes.Description = text
			}
		}
	}
	if message := unexpectedOrderedFields(backupUpdateField, raw, fields, allowed); message != "" {
		return app.BackupUpdate{}, errors.New(message)
	}
	if message := unexpectedOrderedFields("", data, top, []string{backupUpdateField}); message != "" {
		return app.BackupUpdate{}, errors.New(message)
	}
	return changes, nil
}

func parseBackupText(field string, raw json.RawMessage) (*domain.NullableText, string) {
	if isJSONNull(raw) {
		return &domain.NullableText{}, ""
	}
	value, valid := jsonString(raw)
	switch {
	case !valid:
		return nil, invalidActionInput(field, raw, pythonRepr(raw)+" is not of type 'string', 'null'")
	case utf8.RuneCountInString(value) > maxVolumeTextLength:
		return nil, invalidActionInput(field, raw, pythonRepr(raw)+" is too long")
	case field == "description" && strings.ContainsFunc(value, isOutsideCinderPrintable):
		return nil, invalidActionInput(field, raw, pythonRepr(raw)+" does not match the printable character pattern")
	}
	return &domain.NullableText{Value: strings.TrimSpace(value), Valid: true}, ""
}

func isOutsideCinderPrintable(r rune) bool {
	return r >= 0xFFFF || !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Zs)
}

func parseBackupMetadata(raw json.RawMessage, allowNull bool) (map[string]string, string) {
	if isJSONNull(raw) && allowNull {
		return map[string]string{}, ""
	}
	fields, isObject := readOrderedObject(raw)
	if !isObject {
		expected := "'object'"
		if allowNull {
			expected = "'object', 'null'"
		}
		return nil, invalidActionInput(backupMetadataField, raw, pythonRepr(raw)+" is not of type "+expected)
	}
	metadata := make(map[string]string, len(fields))
	var extras []string
	for _, field := range fields {
		if !cinderMetadataKey.MatchString(field.key) {
			extras = append(extras, field.key)
			continue
		}
		value, valid := jsonString(field.value)
		switch {
		case !valid:
			return nil, invalidActionInput(field.key, field.value, pythonRepr(field.value)+" is not of type 'string'")
		case utf8.RuneCountInString(value) > maxVolumeTextLength:
			return nil, invalidActionInput(field.key, field.value, pythonRepr(field.value)+" is too long")
		}
		metadata[field.key] = value
	}
	if len(extras) > 0 {
		return nil, invalidActionInput(backupMetadataField, raw, additionalPropertiesMessage(extras))
	}
	return metadata, ""
}

func unexpectedOrderedFields(path string, raw json.RawMessage, fields []orderedField, allowed []string) string {
	var extras []string
	for _, field := range fields {
		if !slices.Contains(allowed, field.key) {
			extras = append(extras, field.key)
		}
	}
	if len(extras) == 0 {
		return ""
	}
	if path == "" {
		return additionalPropertiesMessage(extras)
	}
	return invalidActionInput(path, raw, additionalPropertiesMessage(extras))
}

func additionalPropertiesMessage(extras []string) string {
	sorted := slices.Clone(extras)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	quoted := make([]string, len(sorted))
	for i, key := range sorted {
		quoted[i] = pythonString(key)
	}
	verb := "was"
	if len(sorted) > 1 {
		verb = "were"
	}
	return "Additional properties are not allowed (" + strings.Join(quoted, ", ") + " " + verb + " unexpected)"
}

func readOrderedObject(data json.RawMessage) ([]orderedField, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, false
	}
	var fields []orderedField
	for decoder.More() {
		token, err := decoder.Token()
		key, isKey := token.(string)
		if err != nil || !isKey {
			return nil, false
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, false
		}
		index := slices.IndexFunc(fields, func(field orderedField) bool { return field.key == key })
		if index >= 0 {
			fields[index].value = value
			continue
		}
		fields = append(fields, orderedField{key: key, value: value})
	}
	return fields, true
}

func lookupField(fields []orderedField, key string) (json.RawMessage, bool) {
	for _, field := range fields {
		if field.key == key {
			return field.value, true
		}
	}
	return nil, false
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func backupMetadataView(r *http.Request, backup domain.Backup) *map[string]string {
	if !volumeVersion(r).AtLeast(3, 43) {
		return nil
	}
	metadata := maps.Clone(backup.Metadata)
	if metadata == nil {
		metadata = map[string]string{}
	}
	return &metadata
}
