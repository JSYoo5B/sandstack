package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func offerFixtureVolume(t *testing.T, f volumePolicyWireFixture) (string, string) {
	t.Helper()
	var created struct {
		Transfer struct {
			ID      string `json:"id"`
			AuthKey string `json:"auth_key"`
		} `json:"transfer"`
	}
	data := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/os-volume-transfer",
		`{"transfer":{"volume_id":"`+fixtureVolumeID+`"}}`, f.owner, http.StatusAccepted)
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Transfer.ID, created.Transfer.AuthKey
}

func resetFixtureVolumeStatus(t *testing.T, f volumePolicyWireFixture, state string) {
	t.Helper()
	status, _, data := request(t, f.instance, http.MethodPost,
		volumePath+"/"+f.adminProject+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-reset_status":{"status":"`+state+`"}}`, f.admin)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L936-L954
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7002-L7019
func TestTransferAcceptanceReportsTheVolumeStateWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	transferID, authKey := offerFixtureVolume(t, f)
	accept := volumePath + "/" + f.adminProject + "/os-volume-transfer/" + transferID + "/accept"
	body := `{"accept":{"auth_key":"` + authKey + `"}}`

	resetFixtureVolumeStatus(t, f, "error")
	moved := f.send(t, http.MethodPost, accept, body, f.admin, http.StatusBadRequest)
	resetFixtureVolumeStatus(t, f, "maintenance")
	maintenance := f.send(t, http.MethodPost, accept, body, f.admin, http.StatusBadRequest)
	resetFixtureVolumeStatus(t, f, "awaiting-transfer")
	f.send(t, http.MethodPost, accept, body, f.admin, http.StatusAccepted)

	assert.JSONEq(t, cinderBadRequest("Invalid volume: Transfer "+transferID+": Volume id "+fixtureVolumeID+
		" expected in awaiting-transfer state."), string(moved))
	assert.JSONEq(t, cinderBadRequest(
		"Invalid volume: The volume cannot accept transfer in maintenance mode."), string(maintenance))
}

func TestGophercloudTransferAcceptanceRefusesMaintenance(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	transferID, authKey := offerFixtureVolume(t, f)
	resetFixtureVolumeStatus(t, f, "maintenance")

	_, err := transfers.Accept(t.Context(), adminVolumeClient(t, f), transferID,
		transfers.AcceptOpts{AuthKey: authKey}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest))
	assert.ErrorContains(t, err, "The volume cannot accept transfer in maintenance mode.")
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L6799-L6813
func TestTransferListFiltersByRecordedProjectsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	transferID, _ := offerFixtureVolume(t, f)
	owner := volumePath + "/" + f.project
	paged := map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.59"}

	for _, path := range []string{owner + "/os-volume-transfer", owner + "/volume-transfers/detail"} {
		source := f.send(t, http.MethodGet, path+"?source_project_id="+f.project, "", paged, http.StatusOK)
		otherSource := f.send(t, http.MethodGet, path+"?source_project_id="+f.adminProject, "", paged, http.StatusOK)
		destination := f.send(t, http.MethodGet, path+"?destination_project_id="+f.project, "", paged, http.StatusOK)

		assert.Contains(t, string(source), transferID)
		assert.JSONEq(t, `{"transfers":[]}`, string(otherSource))
		assert.JSONEq(t, `{"transfers":[]}`, string(destination))
	}
}
