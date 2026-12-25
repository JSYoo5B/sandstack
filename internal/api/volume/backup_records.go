package volume

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	backupExportPolicy = "backup:export-import"
	backupImportPolicy = "backup:backup-import"
)

func (h handler) registerBackupRecordRoutes(router chi.Router) {
	router.Get(backupPath+"/export_record", h.withProject(h.asBackupOwner(h.exportBackupRecord)))
	router.Post(backupsPath+"/import_record", h.withOwningProject(h.importBackupRecord))
}

type backupRecordBody struct {
	BackupService string `json:"backup_service"`
	BackupURL     string `json:"backup_url"`
}

func (h handler) exportBackupRecord(w http.ResponseWriter, r *http.Request, projectID string) {
	backupID := pathParam(r, "backupID")
	if !h.guardBackup(w, r, projectID, backupID, backupGetPolicy, backupExportPolicy) {
		return
	}
	service, url, err := h.service.ExportBackupRecord(projectID, backupID)
	var state app.BackupRecordStateError
	var foreign app.ForeignBackupError
	switch {
	case errors.Is(err, app.ErrBackupNotFound):
		writeBackupNotFound(w, backupID)
	case errors.As(err, &state), errors.As(err, &foreign):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid backup: "+err.Error())
	case errors.Is(err, app.ErrNoBackupService):
		writeNoBackupService(w)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, map[string]backupRecordBody{
			"backup-record": {BackupService: service, BackupURL: url},
		})
	}
}

var importRecordSchema = closedObject([]schemaProperty{
	property("backup-record", closedObject([]schemaProperty{
		property("backup_service", schemaOf(typeIs("string"), minLength(0), maxLength(maxVolumeTextLength))),
		property("backup_url", schemaOf(typeIs("string"), minLength(1))),
	}, required("backup_service", "backup_url"))),
}, required("backup-record"))

func (h handler) importBackupRecord(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	var request struct {
		Record struct {
			Service string `json:"backup_service"`
			URL     any    `json:"backup_url"`
		} `json:"backup-record"`
	}
	// Cinder's base64 format check raises on bad padding before any schema error.
	_ = json.Unmarshal(body, &request)
	var record []byte
	if url, isText := request.Record.URL.(string); isText {
		decoded, err := decodePythonBase64(url)
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
		record = decoded
	}
	if !checkRequestSchema(w, body, importRecordSchema) || !h.authorize(w, r, projectID, backupImportPolicy) {
		return
	}
	userID, ok := h.requestUser(w, r)
	if !ok {
		return
	}
	if err := h.service.RequireBackupService(); err != nil {
		writeFault(w, http.StatusServiceUnavailable, "serviceUnavailable",
			"Service "+request.Record.Service+" could not be found.")
		return
	}
	imported, ok := parseBackupRecord(w, record)
	if !ok {
		return
	}
	imported.Service = request.Record.Service
	backup, err := h.service.ImportBackupRecord(projectID, userID, imported)
	switch {
	case errors.Is(err, app.ErrBackupRecordExists):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid backup: "+err.Error())
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusCreated, struct {
			Backup backupSummaryBody `json:"backup"`
		}{Backup: h.describeBackupSummary(r, backup)})
	}
}

func parseBackupRecord(w http.ResponseWriter, record []byte) (app.BackupImport, bool) {
	refuse := func(reason string) (app.BackupImport, bool) {
		writeInvalidInput(w, reason)
		return app.BackupImport{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(record))
	decoder.UseNumber()
	var decoded any
	if !utf8.Valid(record) || !json.Valid(record) || decoder.Decode(&decoded) != nil {
		return refuse("Can't parse backup record.")
	}
	for _, required := range []struct{ name, missing string }{
		{"id", "Provided backup record is missing an id"},
		{"size", "Provided backup record is missing size attribute"},
	} {
		if found, searchable := recordHolds(decoded, required.name); searchable && !found {
			return refuse(required.missing)
		}
	}
	// Cinder answers 400 when it indexes a record that is no object, or when its
	// quota check compares a size that is no number.
	// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L1702-L1706
	// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L606-L608
	fields, _ := decoded.(map[string]any)
	switch fields["size"].(type) {
	case bool, json.Number:
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestMessage)
		return app.BackupImport{}, false
	}
	id, _ := fields["id"].(string)
	size, sized := app.RecordInteger(fields["size"])
	if id == "" || !sized {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return app.BackupImport{}, false
	}
	return app.BackupImport{ID: id, Size: size, Fields: fields}, true
}

// recordHolds is Python's "in" for a decoded record. Only objects, arrays and
// strings can be searched.
func recordHolds(record any, name string) (found, searchable bool) {
	switch given := record.(type) {
	case map[string]any:
		_, found = given[name]
		return found, true
	case []any:
		return slices.Contains(given, any(name)), true
	case string:
		return strings.Contains(given, name), true
	default:
		return false, false
	}
}

var errBase64Padding = errors.New("incorrect base64 padding")

// decodePythonBase64 skips characters outside the alphabet and stops at
// complete padding, as Python's default base64 decoder does.
func decodePythonBase64(text string) ([]byte, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var data strings.Builder
	quad, padding := 0, 0
	for _, char := range []byte(text) {
		if char == '=' {
			padding++
			if quad >= 2 && quad+padding >= 4 {
				quad = 0
				break
			}
			continue
		}
		if !slices.Contains([]byte(alphabet), char) {
			continue
		}
		data.WriteByte(char)
		quad, padding = (quad+1)%4, 0
	}
	if quad != 0 {
		return nil, errBase64Padding
	}
	return base64.RawStdEncoding.DecodeString(data.String())
}

func writeNoBackupService(w http.ResponseWriter) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Service cinder-backup could not be found.")
}
