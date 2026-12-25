package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/snapshot_manage.py#L85-L93
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L598-L609
func TestSnapshotManageHidesVolumeFromRoleWithoutReadWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := computeRoleToken(t, instance, projectID, "member")
	service := computeRoleToken(t, instance, projectID, "service")
	base := volumePath + "/" + projectID
	status, _, body := request(t, instance, http.MethodPost, base+"/volumes", `{"volume":{"size":1}}`,
		map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	volumeID := created.Volume.ID
	manage := `{"snapshot":{"volume_id":"` + volumeID + `","ref":{"source-name":"snap"}}}`
	headers := func(token string) map[string]string {
		return map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.8"}
	}

	serviceStatus, _, serviceBody := request(t, instance, http.MethodPost, base+"/manageable_snapshots", manage,
		headers(service))
	memberStatus, _, memberBody := request(t, instance, http.MethodPost, base+"/manageable_snapshots", manage,
		headers(member))

	assert.Equal(t, http.StatusNotFound, serviceStatus, "%s", serviceBody)
	assert.Contains(t, string(serviceBody), "Volume "+volumeID+" could not be found.")
	assert.Equal(t, http.StatusForbidden, memberStatus, "%s", memberBody)
}
