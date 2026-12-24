package volume

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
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
	invalid := func(reason string) (app.BackupImport, bool) {
		writeInvalidInput(w, reason)
		return app.BackupImport{}, false
	}
	if !utf8.Valid(record) || !json.Valid(record) {
		return invalid("Can't parse backup record.")
	}
	var fields map[string]json.RawMessage
	if trimmed := bytes.TrimSpace(record); trimmed[0] == '[' {
		return invalid("Provided backup record is missing an id")
	}
	if err := json.Unmarshal(record, &fields); err != nil || fields == nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return app.BackupImport{}, false
	}
	if _, present := fields["id"]; !present {
		return invalid("Provided backup record is missing an id")
	}
	if _, present := fields["size"]; !present {
		return invalid("Provided backup record is missing size attribute")
	}
	imported := app.BackupImport{Fields: fields}
	size, err := strconv.Atoi(string(fields["size"]))
	if json.Unmarshal(fields["id"], &imported.ID) != nil || imported.ID == "" || err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return app.BackupImport{}, false
	}
	imported.Size = size
	return imported, true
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
