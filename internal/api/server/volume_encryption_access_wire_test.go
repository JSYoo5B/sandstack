package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_encryption_metadata.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volumes.py#L213-L228
func TestVolumeEncryptionMetadataAccessWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminBase := volumePath + "/" + f.adminProject
	ownedBase := volumePath + "/" + f.project + "/volumes"
	createID := func(path, body string, headers map[string]string, want int, key string) string {
		var created map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, path, body, headers, want), &created))
		return created[key].ID
	}
	typeID := createID(adminBase+"/types", `{"volume_type":{"name":"secret"}}`, f.admin, http.StatusOK,
		"volume_type")
	f.send(t, http.MethodPost, adminBase+"/types/"+typeID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"back-end","cipher":"aes"}}`, f.admin, http.StatusOK)
	owned := createID(ownedBase, `{"volume":{"size":1,"volume_type":"secret"}}`, f.owner, http.StatusAccepted,
		"volume")
	foreign := createID(adminBase+"/volumes", `{"volume":{"size":1,"volume_type":"secret"}}`, f.admin,
		http.StatusAccepted, "volume")

	member := f.send(t, http.MethodGet, ownedBase+"/"+owned+"/encryption", "", f.owner, http.StatusOK)
	reader := f.send(t, http.MethodGet, ownedBase+"/"+owned+"/encryption", "", f.reader, http.StatusOK)
	admin := f.send(t, http.MethodGet, adminBase+"/volumes/"+owned+"/encryption", "", f.admin, http.StatusOK)
	hidden := f.send(t, http.MethodGet, ownedBase+"/"+foreign+"/encryption", "", f.owner, http.StatusNotFound)
	plain := f.send(t, http.MethodGet, ownedBase+"/"+fixtureVolumeID+"/encryption", "", f.owner, http.StatusOK)

	const expected = `{"encryption_key_id":"00000000-0000-0000-0000-000000000000",` +
		`"control_location":"back-end","provider":"luks","cipher":"aes","key_size":null}`
	assert.JSONEq(t, expected, string(member))
	assert.JSONEq(t, expected, string(reader))
	assert.JSONEq(t, expected, string(admin))
	assert.Contains(t, string(hidden), "Volume "+foreign+" could not be found.")
	assert.JSONEq(t, `{"encryption_key_id":null}`, string(plain))
}
