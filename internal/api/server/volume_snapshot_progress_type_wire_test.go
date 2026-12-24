package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/validators.py#L185-L197
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/validators.py#L439-L459
func TestSnapshotStatusProgressTypeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/snapshots"
	created := f.send(t, http.MethodPost, collection,
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	snapshot := collection + "/" + createdID(t, created, "snapshot")
	update := func(t *testing.T, progress string, status int) []byte {
		return f.send(t, http.MethodPost, snapshot+"/action",
			`{"os-update_snapshot_status":{"status":"available","progress":`+progress+`}}`, f.owner, status)
	}

	for _, test := range []struct{ progress, message string }{
		{`50`, "'int' object is not subscriptable"},
		{`0.5`, "'float' object is not subscriptable"},
		{`true`, "'bool' object is not subscriptable"},
		{`["50%"]`, "int() argument must be a string, a bytes-like object or a real number, not 'list'"},
	} {
		t.Run(test.progress, func(t *testing.T) {
			refused := update(t, test.progress, http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(refused))
		})
	}

	update(t, `{"percent":50}`, http.StatusInternalServerError)
	unchanged, _ := snapshotStatusBody(t, f.send(t, http.MethodGet, snapshot, "", f.owner, http.StatusOK))
	update(t, `0`, http.StatusAccepted)
	settled, _ := snapshotStatusBody(t, f.send(t, http.MethodGet, snapshot, "", f.owner, http.StatusOK))

	assert.Equal(t, "creating", unchanged)
	assert.Equal(t, "available", settled)
}
