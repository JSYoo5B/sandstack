package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1112-L1144
func TestCinderSnapshotOfMaintenanceVolumeWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	elevated := map[string]string{"X-Auth-Token": computeRoleToken(t, instance, projectID, "admin")}
	base := "/volume/v3/" + projectID
	status, _, data := request(t, instance, http.MethodPost, base+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-reset_status":{"status":"maintenance"}}`, elevated)
	require.Equal(t, http.StatusAccepted, status, "%s", data)

	for _, force := range []string{"false", "true"} {
		status, _, data = request(t, instance, http.MethodPost, base+"/snapshots",
			`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","force":`+force+`}}`, elevated)

		assert.Equal(t, http.StatusBadRequest, status, "%s", data)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: The snapshot cannot be created `+
			`when the volume is in maintenance mode."}}`, string(data))
	}
}
