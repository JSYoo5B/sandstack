package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L816-L842
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1936-L1956
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L247-L262
func TestHiddenVolumeTypeRefusesQuotaReservationsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminBase := volumePath + "/" + f.adminProject
	ownedBase := volumePath + "/" + f.project
	createID := func(path, body string, headers map[string]string, want int, key string) string {
		var created map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, path, body, headers, want), &created))
		var object struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(created[key], &object))
		return object.ID
	}
	available := func(base, id string) {
		f.send(t, http.MethodPost, base+"/volumes/"+id+"/action",
			`{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)
	}
	typeID := createID(adminBase+"/types", `{"volume_type":{"name":"hidden"}}`, f.admin, http.StatusOK,
		"volume_type")
	createID(adminBase+"/types", `{"volume_type":{"name":"open"}}`, f.admin, http.StatusOK, "volume_type")
	owned := createID(ownedBase+"/volumes", `{"volume":{"size":1,"volume_type":"hidden"}}`, f.owner,
		http.StatusAccepted, "volume")
	available(adminBase, owned)
	public := createID(ownedBase+"/volumes", `{"volume":{"size":1,"volume_type":"open"}}`, f.owner,
		http.StatusAccepted, "volume")
	available(adminBase, public)
	given := createID(adminBase+"/volumes", `{"volume":{"size":1,"volume_type":"hidden"}}`, f.admin,
		http.StatusAccepted, "volume")
	available(adminBase, given)
	var transfer struct {
		Transfer struct {
			ID      string `json:"id"`
			AuthKey string `json:"auth_key"`
		} `json:"transfer"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, adminBase+"/os-volume-transfer",
		`{"transfer":{"volume_id":"`+given+`"}}`, f.admin, http.StatusAccepted), &transfer))
	f.send(t, http.MethodPut, adminBase+"/types/"+typeID,
		`{"volume_type":{"is_public":false}}`, f.admin, http.StatusOK)

	accept := `{"accept":{"auth_key":"` + transfer.Transfer.AuthKey + `"}}`
	acceptPath := ownedBase + "/os-volume-transfer/" + transfer.Transfer.ID + "/accept"
	accepted := f.send(t, http.MethodPost, acceptPath, accept, f.owner, http.StatusNotFound)
	snapshot := f.send(t, http.MethodPost, ownedBase+"/snapshots",
		`{"snapshot":{"volume_id":"`+owned+`"}}`, f.owner, http.StatusNotFound)
	extended := f.send(t, http.MethodPost, ownedBase+"/volumes/"+owned+"/action",
		`{"os-extend":{"new_size":2}}`, f.owner, http.StatusNotFound)
	into := f.send(t, http.MethodPost, ownedBase+"/volumes/"+public+"/action",
		`{"os-retype":{"new_type":"hidden"}}`, f.owner, http.StatusNotFound)
	f.send(t, http.MethodPost, ownedBase+"/volumes/"+owned+"/action",
		`{"os-retype":{"new_type":"open"}}`, f.owner, http.StatusInternalServerError)
	f.send(t, http.MethodPost, adminBase+"/types/"+typeID+"/action",
		`{"addProjectAccess":{"project":"`+f.project+`"}}`, f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, acceptPath, accept, f.owner, http.StatusAccepted)

	for _, body := range [][]byte{accepted, snapshot, extended, into} {
		assert.Contains(t, string(body), "Volume type "+typeID+" could not be found.")
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L83-L106
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6768-L6787
func TestAdministratorReachesOtherProjectsTransfersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminBase := volumePath + "/" + f.adminProject + "/os-volume-transfer"
	ownedBase := volumePath + "/" + f.project + "/os-volume-transfer"
	var created struct {
		Transfer struct {
			ID string `json:"id"`
		} `json:"transfer"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, ownedBase,
		`{"transfer":{"volume_id":"`+fixtureVolumeID+`","name":"offer"}}`, f.owner, http.StatusAccepted), &created))
	id := created.Transfer.ID

	own := f.send(t, http.MethodGet, adminBase, "", f.admin, http.StatusOK)
	all := f.send(t, http.MethodGet, adminBase+"?all_tenants=1", "", f.admin, http.StatusOK)
	filtered := f.send(t, http.MethodGet, adminBase+"?all_tenants=1&project_id="+f.adminProject, "",
		f.admin, http.StatusOK)
	member := f.send(t, http.MethodGet, ownedBase+"?all_tenants=1&project_id="+f.adminProject, "",
		f.owner, http.StatusOK)
	shown := f.send(t, http.MethodGet, adminBase+"/"+id, "", f.admin, http.StatusOK)
	f.send(t, http.MethodDelete, adminBase+"/"+id, "", f.admin, http.StatusAccepted)
	f.send(t, http.MethodGet, ownedBase+"/"+id, "", f.owner, http.StatusNotFound)

	assert.JSONEq(t, `{"transfers":[]}`, string(own))
	assert.Contains(t, string(all), id)
	assert.JSONEq(t, `{"transfers":[]}`, string(filtered))
	assert.Contains(t, string(member), id)
	assert.Contains(t, string(shown), `"name":"offer"`)
}
