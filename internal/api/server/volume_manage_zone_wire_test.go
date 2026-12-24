package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/manage_existing.py#L31-L97
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L255-L353
func TestManagedVolumeKeepsRequestedZoneWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	create := func(path, key, body string) map[string]any {
		t.Helper()
		return w.asAdmin(http.MethodPost, path, body, http.StatusAccepted)[key].(map[string]any)
	}
	refusal := func(body string) any {
		t.Helper()
		return w.asAdmin(http.MethodPost, "/volumes", body, http.StatusBadRequest)["badRequest"].(map[string]any)["message"]
	}
	backend := create("/volumes", "volume", `{"volume":{"size":1}}`)["id"].(string)
	w.asAdmin(http.MethodPost, "/volumes/"+backend+"/action", `{"os-unmanage":{}}`, http.StatusAccepted)

	managed := create("/manageable_volumes", "volume", `{"volume":{"host":"sandstack@sandstack#sandstack",`+
		`"ref":{"source-name":"volume-`+backend+`"},"availability_zone":"az2"}}`)
	id := managed["id"].(string)
	shown := w.asAdmin(http.MethodGet, "/volumes/"+id, "", http.StatusOK)["volume"].(map[string]any)
	snapshot := create("/snapshots", "snapshot", `{"snapshot":{"volume_id":"`+id+`"}}`)["id"].(string)
	inZone := w.asAdmin(http.MethodGet, "/volumes?availability_zone=az2", "", http.StatusOK)
	inNova := w.asAdmin(http.MethodGet, "/volumes?availability_zone=nova", "", http.StatusOK)
	snapshotsInZone := w.asAdmin(http.MethodGet, "/snapshots?availability_zone=az2", "", http.StatusOK)
	snapshotsInNova := w.asAdmin(http.MethodGet, "/snapshots?availability_zone=nova", "", http.StatusOK)

	assert.Equal(t, "az2", managed["availability_zone"])
	assert.Equal(t, "az2", shown["availability_zone"])
	assert.Equal(t, "available", shown["status"])
	assert.Len(t, inZone["volumes"], 1)
	assert.Empty(t, inNova["volumes"])
	assert.Len(t, snapshotsInZone["snapshots"], 1)
	assert.Empty(t, snapshotsInNova["snapshots"])
	assert.Equal(t, "Availability zone 'az2' is invalid.", refusal(`{"volume":{"snapshot_id":"`+snapshot+`"}}`))
	assert.Equal(t, "Invalid input received: Volume must be in the same availability zone as the snapshot",
		refusal(`{"volume":{"snapshot_id":"`+snapshot+`","availability_zone":"nova"}}`))
	assert.Equal(t, "Invalid input received: Volume must be in the same availability zone as the source volume",
		refusal(`{"volume":{"source_volid":"`+id+`","availability_zone":"nova"}}`))
}
