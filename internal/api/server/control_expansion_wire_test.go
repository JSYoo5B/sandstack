package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f volumePolicyWireFixture) mustControl(t *testing.T, method, path string, want int) {
	t.Helper()
	status, body := f.control(t, method, path)
	require.Equal(t, want, status, "%s %s: %s", method, path, body)
}

func (f volumePolicyWireFixture) downloadStatus(t *testing.T, imageID string) int {
	t.Helper()
	status, _, _ := request(t, f.instance, http.MethodGet, imagesPath+"/"+imageID+"/file", "", f.owner)
	return status
}

func shownStatus(t *testing.T, key string, data []byte) string {
	t.Helper()
	var shown map[string]struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(data, &shown))
	return shown[key].Status
}

func TestImageDataControlsAcceptUploadedImagesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	status, _, body := request(t, f.instance, http.MethodPost, imagesPath,
		`{"name":"uploaded","container_format":"bare","disk_format":"raw"}`, f.owner)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var image struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &image))
	id := image.ID
	deactivated := "/image/images/" + id + "/deactivated"
	unavailable := "/image/images/" + id + "/unavailable-download"

	for _, control := range []string{deactivated, unavailable} {
		f.mustControl(t, http.MethodPut, control, http.StatusConflict)
		f.mustControl(t, http.MethodDelete, control, http.StatusNoContent)
	}
	upload := maps.Clone(f.owner)
	upload["Content-Type"] = "application/octet-stream"
	status, _, body = request(t, f.instance, http.MethodPut, imagesPath+"/"+id+"/file", "image bytes", upload)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	f.mustControl(t, http.MethodPut, unavailable, http.StatusNoContent)
	assert.Equal(t, http.StatusOK, f.downloadStatus(t, fixtureImageID))
	f.mustControl(t, http.MethodPut, deactivated, http.StatusNoContent)
	assert.Equal(t, http.StatusForbidden, f.downloadStatus(t, id))
	f.mustControl(t, http.MethodDelete, deactivated, http.StatusNoContent)
	assert.Equal(t, http.StatusServiceUnavailable, f.downloadStatus(t, id))
	assert.Equal(t, http.StatusOK, f.downloadStatus(t, id))

	for _, control := range []string{"deactivated", "unavailable-download"} {
		f.mustControl(t, http.MethodPut, "/image/images/missing/"+control, http.StatusNotFound)
	}
}

func TestVolumeFaultDeletionReleasesEveryErrorStatusWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := "/volumes/" + fixtureVolumeID

	for _, state := range []string{
		"error", "error_extending", "error_restoring", "error_managing", "error_deleting",
	} {
		t.Run(state, func(t *testing.T) {
			f.adminRequest(t, http.MethodPost, volume+"/action",
				`{"os-reset_status":{"status":"`+state+`"}}`, http.StatusAccepted)

			f.mustControl(t, http.MethodDelete, "/volume"+volume+"/fault", http.StatusNoContent)

			assert.Equal(t, "available", f.volumeStatus(t))
		})
	}
}

func (f volumePolicyWireFixture) volumeStatus(t *testing.T) string {
	t.Helper()
	return shownStatus(t, "volume", f.send(t, http.MethodGet,
		volumePath+"/"+f.project+"/volumes/"+fixtureVolumeID, "", f.owner, http.StatusOK))
}

func TestManagedSnapshotWithoutBackendObjectConflictsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	original := ownerSnapshot(t, f)
	f.adminRequest(t, http.MethodPost, "/snapshots/"+original+"/action", `{"os-unmanage":{}}`, http.StatusAccepted)
	manage := func() string {
		return createdID(t, f.adminRequest(t, http.MethodPost, "/os-snapshot-manage",
			fmt.Sprintf(`{"snapshot":{"volume_id":%q,"ref":{"source-name":"_snapshot-%s"}}}`,
				fixtureVolumeID, original), http.StatusAccepted), "snapshot")
	}
	first, second := manage(), manage()

	f.mustControl(t, http.MethodPut, "/volume/snapshots/"+first+"/complete-create", http.StatusNoContent)
	status, body := f.control(t, http.MethodPut, "/volume/snapshots/"+second+"/complete-create")

	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "Snapshot creation cannot change to the requested outcome\n", body)
	for id, want := range map[string]string{first: "available", second: "error"} {
		shown := f.adminRequest(t, http.MethodGet, "/snapshots/"+id, "", http.StatusOK)
		assert.Equal(t, want, shownStatus(t, "snapshot", shown))
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1201-L1239
func TestVolumeRevertControlsWire(t *testing.T) {
	for control, want := range map[string]string{"complete-revert": "available", "fail-revert": "error"} {
		t.Run(control, func(t *testing.T) {
			f := newVolumePolicyWireFixture(t)
			versioned := maps.Clone(f.owner)
			versioned["OpenStack-API-Version"] = "volume 3.40"
			projectPath := volumePath + "/" + f.project
			path := "/volume/volumes/" + fixtureVolumeID + "/" + control
			f.mustControl(t, http.MethodPut, path, http.StatusConflict)
			snapshot := createdID(t, f.send(t, http.MethodPost, projectPath+"/snapshots",
				`{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, f.owner, http.StatusAccepted), "snapshot")
			f.send(t, http.MethodPost, projectPath+"/volumes/"+fixtureVolumeID+"/action",
				`{"revert":{"snapshot_id":"`+snapshot+`"}}`, versioned, http.StatusConflict)
			require.Equal(t, "reverting", f.volumeStatus(t))

			f.mustControl(t, http.MethodPut, path, http.StatusNoContent)

			assert.Equal(t, want, f.volumeStatus(t))
			f.mustControl(t, http.MethodPut, path, http.StatusConflict)
			f.mustControl(t, http.MethodPut, "/volume/volumes/missing/"+control, http.StatusNotFound)
			shown := f.send(t, http.MethodGet, projectPath+"/snapshots/"+snapshot, "", f.owner, http.StatusOK)
			assert.Equal(t, "creating", shownStatus(t, "snapshot", shown))
		})
	}
}

func TestShareControlRefusesUnknownProjectWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	const share = "/_sandstack/shares/0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d01"

	refused, _, message := request(t, f.instance, http.MethodPut, share, `{"project_id":"missing"}`, adminHeaders)
	absent, _, _ := request(t, f.instance, http.MethodGet, share, "", adminHeaders)
	accepted, _, body := request(t, f.instance, http.MethodPut, share,
		fmt.Sprintf(`{"project_id":%q}`, f.adminProject), adminHeaders)

	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, "Project not found\n", string(message))
	assert.Equal(t, http.StatusNotFound, absent)
	assert.Equal(t, http.StatusNoContent, accepted, "%s", body)
}
