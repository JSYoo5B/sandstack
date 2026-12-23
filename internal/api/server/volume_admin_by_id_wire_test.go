package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L338-L371
func TestAdministratorCreatesFromAnotherProjectsResourcesByIDWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	volume := w.create(`"size":1`)
	snapshot := w.post("/snapshots", `{"snapshot":{"volume_id":"`+volume+`"}}`)["snapshot"].(map[string]any)["id"].(string)
	backup := w.post("/backups", `{"backup":{"volume_id":"`+volume+`"}}`)["backup"].(map[string]any)["id"].(string)
	owned := func(resource, key, id string) {
		t.Helper()
		w.send(w.token, http.MethodGet, w.project+"/"+resource+"/"+id, "", http.StatusNotFound)
		w.asAdmin(http.MethodGet, "/"+resource+"/"+id, "", http.StatusOK)
	}
	create := func(path, body, key string) string {
		t.Helper()
		created := w.asAdmin(http.MethodPost, path, body, http.StatusAccepted)
		return created[key].(map[string]any)["id"].(string)
	}

	for _, source := range []string{
		`"source_volid":"` + volume + `"`, `"snapshot_id":"` + snapshot + `"`, `"backup_id":"` + backup + `"`,
	} {
		owned("volumes", "volume", create("/volumes", `{"volume":{`+source+`}}`, "volume"))
	}
	owned("snapshots", "snapshot", create("/snapshots", `{"snapshot":{"volume_id":"`+volume+`"}}`, "snapshot"))
	owned("backups", "backup", create("/backups",
		`{"backup":{"volume_id":"`+volume+`","snapshot_id":"`+snapshot+`"}}`, "backup"))
	restored := w.asAdmin(http.MethodPost, "/backups/"+backup+"/restore", `{"restore":{}}`, http.StatusAccepted)
	owned("volumes", "volume", restored["restore"].(map[string]any)["volume_id"].(string))
	w.asAdmin(http.MethodPost, "/backups/"+backup+"/restore", `{"restore":{"volume_id":"`+volume+`"}}`,
		http.StatusAccepted)
	w.asAdmin(http.MethodPost, "/volumes/"+volume+"/action", `{"os-extend":{"new_size":2}}`, http.StatusAccepted)
	assert.EqualValues(t, 2, w.volume(volume)["size"])
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L131-L175
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6768-L6787
func TestAdministratorAttachmentsAndTransfersFollowTheVolumeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	volume := w.create(`"size":1`)

	attachment := w.asAdmin(http.MethodPost, "/attachments",
		`{"attachment":{"volume_uuid":"`+volume+`"}}`,
		http.StatusOK)["attachment"].(map[string]any)["id"].(string)

	w.send(w.token, http.MethodGet, w.project+"/attachments/"+attachment, "", http.StatusOK)
	w.asAdmin(http.MethodGet, "/attachments/"+attachment, "", http.StatusOK)
	w.asAdmin(http.MethodDelete, "/attachments/"+attachment, "", http.StatusOK)
	transfer := w.asAdmin(http.MethodPost, "/volume-transfers", `{"transfer":{"volume_id":"`+volume+`"}}`,
		http.StatusAccepted)["transfer"].(map[string]any)["id"].(string)
	w.send(w.token, http.MethodGet, w.project+"/volume-transfers/"+transfer, "", http.StatusOK)
	w.asAdmin(http.MethodGet, "/volume-transfers/"+transfer, "", http.StatusOK)
	w.asAdmin(http.MethodDelete, "/volume-transfers/"+transfer, "", http.StatusAccepted)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L7420-L7431
func TestAdministratorCreatesVolumeInAnotherProjectsGroupWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	groupType := w.asAdmin(http.MethodPost, "/group_types", `{"group_type":{"name":"ordinary"}}`,
		http.StatusAccepted)["group_type"].(map[string]any)["id"].(string)
	group := w.post("/groups", `{"group":{"group_type":"`+groupType+
		`","volume_types":["__DEFAULT__"]}}`)["group"].(map[string]any)["id"].(string)

	w.asAdmin(http.MethodPost, "/volumes",
		`{"volume":{"size":1,"volume_type":"__DEFAULT__","group_id":"`+group+`"}}`, http.StatusAccepted)
}
