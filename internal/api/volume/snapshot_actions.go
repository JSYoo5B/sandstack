package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	updateSnapshotStatusAction = "os-update_snapshot_status"

	snapshotUpdateStatusPolicy = "snapshot_extension:snapshot_actions:update_snapshot_status"
	snapshotUnmanagePolicy     = "snapshot_extension:snapshot_unmanage"
)

var updateSnapshotStatusSchema = actionSchema(updateSnapshotStatusAction, closedObject([]schemaProperty{
	property("status", schemaOf(typeIs("string"))),
	property("progress", schemaOf(formatIs("progress", checkProgressFormat))),
}, required("status")))

const snapshotInGroupMessage = "Invalid snapshot: Snapshot status must be available or error " +
	"and must not be part of a group."

func checkProgressFormat(node schemaNode) (bool, *schemaFault) {
	if message := progressTypeError(node.value); message != "" {
		return false, directFault(message)
	}
	if node.value.kind != kindString || node.value.text == "" {
		return true, nil
	}
	characters := []rune(node.value.text)
	last := len(characters) - 1
	percentage, ok := integers.Parse(string(characters[:last]))
	if !ok {
		return false, directFault("Invalid input received: progress must be an integer percentage")
	}
	inRange := !strings.HasPrefix(percentage, "-") &&
		(len(percentage) < 3 || percentage == "100")
	if !inRange || characters[last] != '%' {
		return false, directFault("Invalid input received: progress must be an integer percentage between 0 and 100")
	}
	return true, nil
}

// progressTypeError is the TypeError Cinder's progress format raises for a
// truthy value it cannot slice or convert. A nonempty object raises KeyError
// instead, which the schema validator does not catch.
func progressTypeError(value *jsonValue) string {
	switch value.kind {
	case kindBoolean:
		if value.flag {
			return "'bool' object is not subscriptable"
		}
	case kindNumber:
		if number, _ := strconv.ParseFloat(string(value.raw), 64); number == 0 {
			return ""
		}
		if value.isType("integer") {
			return "'int' object is not subscriptable"
		}
		return "'float' object is not subscriptable"
	case kindArray:
		if len(value.items) > 0 {
			return "int() argument must be a string, a bytes-like object or a real number, not 'list'"
		}
	}
	return ""
}

func (h handler) updateSnapshotStatus(
	w http.ResponseWriter, r *http.Request, projectID, snapshotID string, data []byte, body json.RawMessage,
) {
	if !checkRequestSchema(w, data, updateSnapshotStatusSchema) {
		return
	}
	var params struct {
		Status   string `json:"status"`
		Progress any    `json:"progress"`
	}
	_ = json.Unmarshal(body, &params)
	progress, text := params.Progress.(string)
	if !text && truthyJSON(params.Progress) {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	if !h.guardSnapshot(w, r, projectID, snapshotID, snapshotUpdateStatusPolicy) {
		return
	}
	err := h.service.UpdateSnapshotStatus(projectID, snapshotID, params.Status, progress)
	var statusErr app.SnapshotStatusError
	switch {
	case err == nil:
		writeEmptyBody(w, http.StatusAccepted)
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
	case errors.As(err, &statusErr):
		writeFault(w, http.StatusBadRequest, "badRequest", statusErr.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func truthyJSON(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}

func (h handler) unmanageSnapshot(
	w http.ResponseWriter, r *http.Request, projectID, snapshotID string, data []byte,
) {
	if !checkRequestSchema(w, data, unmanageSchema) || !h.guardSnapshot(w, r, projectID, snapshotID,
		snapshotGetPolicy, snapshotUnmanagePolicy, snapshotDeletePolicy) {
		return
	}
	err := h.service.UnmanageSnapshot(projectID, snapshotID)
	switch {
	case err == nil:
		writeEmptyBody(w, http.StatusAccepted)
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
	case errors.Is(err, app.ErrSnapshotStateConflict), errors.Is(err, app.ErrSnapshotInGroup):
		writeFault(w, http.StatusBadRequest, "badRequest",
			snapshotInGroupMessage)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}
