package compute

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const assistedSnapshotPolicyPrefix = "os_compute_api:os-assisted-volume-snapshots:"

var assistedText = schema{typeRule("string"), minLengthRule(1)}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/assisted_volume_snapshots.py
var assistedSnapshotSchema = envelopeSchema("snapshot", schema{
	typeRule("object"),
	propertiesRule(
		property{"volume_id", assistedText},
		property{"create_info", schema{
			typeRule("object"),
			propertiesRule(
				property{"snapshot_id", assistedText},
				property{"type", schema{typeRule("string"), enumRule(pyValue{kind: pyString, text: "qcow2"})}},
				property{"new_file", assistedText},
				property{"id", assistedText},
			),
			requiredRule("snapshot_id", "type", "new_file"),
			closedRule("snapshot_id", "type", "new_file", "id"),
		}},
	),
	requiredRule("volume_id", "create_info"),
	closedRule("volume_id", "create_info"),
})

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/assisted_volume_snapshots.py
func (h handler) registerAssistedSnapshots(router chi.Router, prefix string) {
	snapshots := prefix + "/os-assisted-volume-snapshots"
	router.Post(snapshots, h.withProject(h.createAssistedSnapshot))
	router.Delete(snapshots+"/{snapshotID}", h.withProject(h.deleteAssistedSnapshot))
}

func (h handler) createAssistedSnapshot(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "snapshot")
	if !ok || !validateNovaBody(w, body, assistedSnapshotSchema) ||
		!h.authorize(w, scope, assistedSnapshotPolicyPrefix+"create", policy.Target{}) {
		return
	}
	snapshot := body.fields["snapshot"]
	volumeID := snapshot.fields["volume_id"].text
	if err := h.attachments.CheckAssistedSnapshot(volumeID, "do_volume_snapshot_create", false); err != nil {
		if errors.Is(err, appcompute.ErrVolumeMappingMultiattach) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Block Device Mapping "+volumeID+
				" is a multi-attach volume and is not valid for this operation.")
			return
		}
		writeAssistedSnapshotError(w, volumeID, err)
		return
	}
	var id *string
	if value, ok := snapshot.fields["create_info"].field("id"); ok {
		id = &value.text
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": struct {
		ID       *string `json:"id"`
		VolumeID string  `json:"volumeId"`
	}{id, volumeID}})
}

func (h handler) deleteAssistedSnapshot(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	query := webob.Query(r.URL.RawQuery)
	if scope.version.atLeast(apiCleanupVersion) {
		if fault := unexpectedQueryFault(r.URL.RawQuery, []string{"delete_info"}); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	if !h.authorize(w, scope, assistedSnapshotPolicyPrefix+"delete", policy.Target{}) {
		return
	}
	values := query["delete_info"]
	if len(values) == 0 {
		writeFault(w, http.StatusBadRequest, "badRequest", "'delete_info'")
		return
	}
	var decoded any
	if err := json.Unmarshal([]byte(values[len(values)-1]), &decoded); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", "Expecting value: line 1 column 1 (char 0)")
		return
	}
	info, ok := decoded.(map[string]any)
	if !ok {
		writeUnexpectedFault(w, "TypeError")
		return
	}
	raw, ok := info["volume_id"]
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", "'volume_id'")
		return
	}
	volumeID, _ := raw.(string)
	merge := info["merge_target_file"] != nil
	if err := h.attachments.CheckAssistedSnapshot(volumeID, "do_volume_snapshot_delete", merge); err != nil {
		writeAssistedSnapshotError(w, volumeID, err)
		return
	}
	writeEmpty(w, http.StatusNoContent)
}

func writeAssistedSnapshotError(w http.ResponseWriter, volumeID string, err error) {
	var instance *appcompute.InstanceError
	switch {
	case errors.Is(err, appcompute.ErrVolumeMappingNotFound):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"No volume Block Device Mapping with id "+volumeID+".")
	case errors.Is(err, appcompute.ErrVolumeMappingMultiattach):
		// Nova catches this error only when creating.
		writeUnexpectedFault(w, "nova.exception.VolumeBDMIsMultiAttach")
	case errors.As(err, &instance):
		writeFault(w, http.StatusBadRequest, "badRequest", instance.Message)
	default:
		writeUnexpectedFault(w, "Exception")
	}
}
