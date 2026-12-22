package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_encryption.py#L37-L162
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_type_encryption.py
func TestVolumeTypeEncryptionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	types := volumePath + "/" + f.adminProject + "/types"
	var createdType struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, types, `{"volume_type":{"name":"secret"}}`,
		f.admin, http.StatusOK), &createdType))
	typeID := createdType.VolumeType.ID
	collection := types + "/" + typeID + "/encryption"
	item := collection + "/any"
	const minimal = `{"encryption":{"provider":"luks","control_location":"front-end"}}`
	post := func(body string, want int) []byte {
		return f.send(t, http.MethodPost, collection, body, f.admin, want)
	}

	member := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/types/"+typeID+"/encryption", "",
		f.owner, http.StatusForbidden)
	empty := f.send(t, http.MethodGet, collection, "", f.admin, http.StatusOK)
	emptyItem := f.send(t, http.MethodGet, collection+"/cipher", "", f.admin, http.StatusNotFound)
	missingProvider := post(`{"encryption":{"control_location":"front-end"}}`, http.StatusBadRequest)
	padded := post(`{"encryption":{"provider":"luks","control_location":"front-end","key_size":"05"}}`,
		http.StatusBadRequest)
	overflow := post(`{"encryption":{"provider":"luks","control_location":"front-end","key_size":"2147483648"}}`,
		http.StatusBadRequest)
	absentUpdate := f.send(t, http.MethodPut, item, `{"encryption":{}}`, f.admin, http.StatusNotFound)
	created := post(`{"encryption":{"provider":"luks","control_location":"front-end","key_size":"256","note":1}}`,
		http.StatusOK)
	duplicate := post(minimal, http.StatusBadRequest)
	updated := f.send(t, http.MethodPut, item, `{"encryption":{"cipher":"aes","key_size":null}}`,
		f.admin, http.StatusOK)
	f.send(t, http.MethodPut, item, `{"encryption":{"note":"x"}}`, f.admin, http.StatusInternalServerError)
	shown := f.send(t, http.MethodGet, collection, "", f.admin, http.StatusOK)
	cipher := f.send(t, http.MethodGet, collection+"/cipher", "", f.admin, http.StatusOK)
	unknownType := f.send(t, http.MethodGet, types+"/"+missingSourceID+"/encryption", "",
		f.admin, http.StatusNotFound)

	assertCinderPolicyRefusal(t, member, "volume_extension:volume_type_encryption:get")
	assert.JSONEq(t, `{}`, string(empty))
	assert.Contains(t, string(emptyItem), "Volume type encryption for type "+typeID+" does not exist.")
	assert.Contains(t, string(missingProvider), "'provider' is a required property")
	assert.Contains(t, string(padded), "key_size must be an integer.")
	assert.Contains(t, string(overflow), "Error writing field to database")
	assert.Contains(t, string(absentUpdate), "does not exist.")
	var response struct {
		Encryption map[string]any `json:"encryption"`
	}
	require.NoError(t, json.Unmarshal(created, &response))
	encryptionID := response.Encryption["encryption_id"]
	assert.Equal(t, map[string]any{
		"provider": "luks", "control_location": "front-end", "key_size": float64(256), "note": float64(1),
		"volume_type_id": typeID, "encryption_id": encryptionID,
	}, response.Encryption)
	assert.Contains(t, string(duplicate), "Volume type encryption for type "+typeID+" already exists.")
	assert.JSONEq(t, `{"encryption":{"cipher":"aes","key_size":null}}`, string(updated))
	var columns map[string]any
	require.NoError(t, json.Unmarshal(shown, &columns))
	assert.ElementsMatch(t, []string{"encryption_id", "volume_type_id", "cipher", "key_size", "provider",
		"control_location", "created_at", "updated_at", "deleted_at", "deleted"}, mapKeys(columns))
	assert.Equal(t, encryptionID, columns["encryption_id"])
	assert.NotNil(t, columns["updated_at"])
	assert.JSONEq(t, `{"cipher":"aes"}`, string(cipher))
	assert.Contains(t, string(unknownType), "Volume type "+missingSourceID+" could not be found.")

	f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/volumes",
		`{"volume":{"size":1,"volume_type":"secret"}}`, f.admin, http.StatusAccepted)
	inUseCreate := post(minimal, http.StatusBadRequest)
	inUseUpdate := f.send(t, http.MethodPut, item, `{"encryption":{}}`, f.admin, http.StatusBadRequest)
	inUseDelete := f.send(t, http.MethodDelete, item, "", f.admin, http.StatusBadRequest)

	assert.Contains(t, string(inUseCreate), "Cannot create encryption specs. Volume type in use.")
	assert.Contains(t, string(inUseUpdate), "Cannot update encryption specs. Volume type in use.")
	assert.Contains(t, string(inUseDelete), "Cannot delete encryption specs. Volume type in use.")
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumetypes/requests.go
func TestGophercloudAdminManagesVolumeTypeEncryption(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	volumeType, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{Name: "secret"}).Extract()
	require.NoError(t, err)

	created, err := volumetypes.CreateEncryption(ctx, client, volumeType.ID, volumetypes.CreateEncryptionOpts{
		KeySize: 256, Provider: "luks", ControlLocation: "front-end", Cipher: "aes-xts-plain64",
	}).Extract()
	require.NoError(t, err)
	updated, err := volumetypes.UpdateEncryption(ctx, client, volumeType.ID, created.EncryptionID,
		volumetypes.UpdateEncryptionOpts{
			KeySize: 128, Provider: "plain", ControlLocation: "back-end", Cipher: "aes",
		}).Extract()
	require.NoError(t, err)
	got, err := volumetypes.GetEncryption(ctx, client, volumeType.ID).Extract()
	require.NoError(t, err)
	spec, err := volumetypes.GetEncryptionSpec(ctx, client, volumeType.ID, "provider").Extract()
	require.NoError(t, err)
	require.NoError(t, volumetypes.DeleteEncryption(ctx, client, volumeType.ID, created.EncryptionID).ExtractErr())
	deleteAgain := volumetypes.DeleteEncryption(ctx, client, volumeType.ID, created.EncryptionID).ExtractErr()

	assert.Equal(t, volumeType.ID, created.VolumeTypeID)
	assert.Equal(t, 128, updated.KeySize)
	assert.Equal(t, created.EncryptionID, got.EncryptionID)
	assert.Equal(t, "back-end", got.ControlLocation)
	assert.Equal(t, 128, got.KeySize)
	assert.NotEmpty(t, got.UpdatedAt)
	assert.Equal(t, map[string]any{"provider": "plain"}, spec)
	assert.ErrorContains(t, deleteAgain, "404")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_encryption_metadata.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L355-L500
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L298-L316
func TestEncryptedVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	base := volumePath + "/" + f.adminProject
	volumeType, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{Name: "secret"}).Extract()
	require.NoError(t, err)
	_, err = volumetypes.CreateEncryption(ctx, client, volumeType.ID, volumetypes.CreateEncryptionOpts{
		KeySize: 256, Provider: "luks", ControlLocation: "front-end",
	}).Extract()
	require.NoError(t, err)

	source, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1, VolumeType: "secret"}, nil).Extract()
	require.NoError(t, err)
	item := base + "/volumes/" + source.ID
	f.send(t, http.MethodPost, base+"/volumes/"+source.ID+"/action", `{"os-reset_status":{"status":"available"}}`,
		f.admin, http.StatusAccepted)
	clone, err := volumes.Create(ctx, client, volumes.CreateOpts{SourceVolID: source.ID}, nil).Extract()
	require.NoError(t, err)
	mismatch := f.send(t, http.MethodPost, base+"/volumes",
		`{"volume":{"source_volid":"`+source.ID+`","volume_type":"standard"}}`, f.admin, http.StatusBadRequest)
	shown, err := volumes.Get(ctx, client, clone.ID).Extract()
	require.NoError(t, err)
	all := f.send(t, http.MethodGet, item+"/encryption", "", f.admin, http.StatusOK)
	status, headers, provider := request(t, f.instance, http.MethodGet, item+"/encryption/provider", "", f.admin)
	emptyStatus, _, empty := request(t, f.instance, http.MethodGet, item+"/encryption/cipher", "", f.admin)
	f.send(t, http.MethodGet, item+"/encryption/key_size", "", f.admin, http.StatusInternalServerError)
	f.send(t, http.MethodGet, item+"/encryption/absent", "", f.admin, http.StatusInternalServerError)
	missing := f.send(t, http.MethodGet, base+"/volumes/"+missingSourceID+"/encryption", "",
		f.admin, http.StatusNotFound)
	connection := f.send(t, http.MethodPost, item+"/action",
		`{"os-initialize_connection":{"connector":{}}}`, f.admin, http.StatusOK)

	assert.True(t, source.Encrypted)
	assert.True(t, shown.Encrypted)
	assert.Contains(t, string(mismatch), "Invalid volume_type provided: ")
	assert.JSONEq(t, `{"encryption_key_id":"00000000-0000-0000-0000-000000000000",`+
		`"control_location":"front-end","provider":"luks","cipher":"","key_size":256}`, string(all))
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Equal(t, "luks", string(provider))
	assert.Equal(t, http.StatusOK, emptyStatus)
	assert.Empty(t, empty)
	assert.Contains(t, string(missing), "Volume "+missingSourceID+" could not be found.")
	assert.Contains(t, string(connection), `"encrypted":true`)
}
