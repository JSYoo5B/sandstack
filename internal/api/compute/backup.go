package compute

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const imageIDMicroversion = 45

var backupMetadataValue = schema{typeRule("string"), maxLengthRule(255)}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/create_backup.py#L19-L39
var createBackupSchema = envelopeSchema("createBackup", schema{
	typeRule("object"),
	propertiesRule(
		property{"name", aggregateName},
		property{"backup_type", schema{typeRule("string")}},
		property{"rotation", schema{
			typeRule("integer", "string"), patternRule(anchoredPattern("^[0-9]*$", `^[0-9]*$`)),
			minimumRule(0, "0"), minLengthRule(1),
		}},
		property{"metadata", schema{
			typeRule("object"),
			patternPropertiesRule(extraSpecKeyPattern, backupMetadataValue),
			closedPatternRule(extraSpecKeyPattern),
		}},
	),
	requiredRule("name", "backup_type", "rotation"),
	closedRule("name", "backup_type", "rotation", "metadata"),
})

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/create_backup.py#L33-L102
func (h handler) createServerBackup(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !validateNovaBody(w, body, createBackupSchema) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-create-backup")
	if !allowed {
		return
	}
	fields := body.fields["createBackup"].fields
	spec := appcompute.BackupSpec{
		Name: pythontext.TrimSpace(fields["name"].text), Type: fields["backup_type"].text,
		Rotation: backupRotation(fields["rotation"]), Metadata: map[string]string{},
		Quota: !scope.version.atLeast(39),
	}
	for key, value := range fields["metadata"].fields {
		spec.Metadata[key] = value.text
	}
	serverID := pathParam(r, "serverID")
	imageID, err := h.servers.Backup(scope.actionRequest(), serverID, spec)
	var stateErr *appcompute.InvalidStateError
	var unqualified *appcompute.UnqualifiedStateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrImageMetadataQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrBackupVolumeBacked):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, &unqualified):
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(serverID, "createBackup"))
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case writeImageCreateFault(w, err):
	case writeImageFieldFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to back up the server.")
	case scope.version.atLeast(imageIDMicroversion):
		writeJSON(w, http.StatusAccepted, map[string]string{"image_id": imageID})
	default:
		if spec.Rotation > 0 {
			w.Header().Set("Location", h.endpointURL(r, Path+"/images/"+url.PathEscape(imageID)))
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusAccepted)
	}
}

func backupRotation(value pyValue) int {
	if value.kind == pyString {
		rotation, err := strconv.Atoi(value.text)
		if err != nil {
			return math.MaxInt
		}
		return rotation
	}
	if value.number >= math.MaxInt {
		return math.MaxInt
	}
	return int(value.number)
}

func invalidStateFault(serverID, action string) string {
	return "Instance " + serverID + " is in an invalid state for '" + action + "'"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/deferred_delete.py#L34-L51
func (h handler) restoreServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-deferred-delete:restore")
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	err := h.servers.Restore(scope.actionRequest(), serverID)
	var stateErr *appcompute.InvalidStateError
	switch {
	case errors.Is(err, appcompute.ErrServerLocked):
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(serverID, "restore"))
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrQuotaExceeded):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	default:
		writeAdminActionResult(w, r, err)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/deferred_delete.py#L53-L69
func (h handler) forceDeleteServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-deferred-delete:force")
	if !allowed {
		return
	}
	writeAdminActionResult(w, r, h.servers.Delete(scope.actionRequest(), pathParam(r, "serverID")))
}
