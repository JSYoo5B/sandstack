package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (w completedOperationsWire) asAdmin(method, path, body string, want int) map[string]any {
	w.t.Helper()
	return w.send(w.admin, method, w.adminProject+path, body, want)
}

func (w completedOperationsWire) createdType(name string) string {
	w.t.Helper()
	created := w.asAdmin(http.MethodPost, "/types", `{"volume_type":{"name":"`+name+`"}}`, http.StatusOK)
	return created["volume_type"].(map[string]any)["id"].(string)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py#L183-L275
func TestCompletedOperationsKeepRefusedGroupCopyWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	created := w.asAdmin(http.MethodPost, "/group_types", `{"group_type":{"name":"ordinary"}}`,
		http.StatusAccepted)
	groupType := created["group_type"].(map[string]any)["id"].(string)
	group := w.post("/groups", `{"group":{"group_type":"`+groupType+
		`","volume_types":["__DEFAULT__"]}}`)["group"].(map[string]any)["id"].(string)
	w.create(`"size":1,"volume_type":"__DEFAULT__","group_id":"` + group + `"`)
	snapshot := w.post("/group_snapshots",
		`{"group_snapshot":{"group_id":"`+group+`"}}`)["group_snapshot"].(map[string]any)["id"].(string)
	w.asAdmin(http.MethodPut, "/os-services/disable-log-reason",
		`{"host":"sandstack@sandstack","binary":"cinder-volume","disabled_reason":"test"}`, http.StatusOK)

	for _, source := range []string{`"source_group_id":"` + group, `"group_snapshot_id":"` + snapshot} {
		w.send(w.token, http.MethodPost, w.project+"/groups/action",
			`{"create-from-src":{`+source+`","name":"copy"}}`, http.StatusBadRequest)
	}

	listed := w.send(w.token, http.MethodGet, w.project+"/groups/detail", "", http.StatusOK)["groups"]
	var copies []string
	for _, entry := range listed.([]any) {
		found := entry.(map[string]any)
		if found["id"] != group {
			assert.Equal(t, "creating", found["status"])
			copies = append(copies, found["id"].(string))
		}
	}
	require.Len(t, copies, 2)
	w.asAdmin(http.MethodPost, "/groups/"+copies[0]+"/action", `{"reset_status":{"status":"available"}}`,
		http.StatusAccepted)
	w.send(w.token, http.MethodPost, w.project+"/groups/"+copies[1]+"/action",
		`{"delete":{"delete-volumes":true}}`, http.StatusAccepted)
}
