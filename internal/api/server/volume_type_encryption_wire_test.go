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
	negative := f.send(t, http.MethodPut, item, `{"encryption":{"key_size":"-1"}}`, f.admin,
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
	assert.Contains(t, string(overflow), "2147483648 is greater than the maximum of 2147483647")
	assert.Contains(t, string(negative), "-1 is less than the minimum of 0")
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
		KeySize: 256, Provider: "luks", ControlLocation: "front-end", Cipher: "aes",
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
	detail := f.send(t, http.MethodGet, item, "", map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.64",
	}, http.StatusOK)
	status, headers, provider := request(t, f.instance, http.MethodGet, item+"/encryption/provider", "", f.admin)
	cipherStatus, _, cipher := request(t, f.instance, http.MethodGet, item+"/encryption/cipher", "", f.admin)
	f.send(t, http.MethodGet, item+"/encryption/key_size", "", f.admin, http.StatusInternalServerError)
	f.send(t, http.MethodGet, item+"/encryption/absent", "", f.admin, http.StatusInternalServerError)
	missing := f.send(t, http.MethodGet, base+"/volumes/"+missingSourceID+"/encryption", "",
		f.admin, http.StatusNotFound)
	connection := f.send(t, http.MethodPost, item+"/action",
		`{"os-initialize_connection":{"connector":{}}}`, f.admin, http.StatusOK)

	assert.True(t, source.Encrypted)
	assert.True(t, shown.Encrypted)
	assert.Contains(t, string(mismatch), "Invalid volume_type provided: ")
	assert.NotContains(t, string(detail), `"encryption_key_id"`)
	assert.JSONEq(t, `{"encryption_key_id":"00000000-0000-0000-0000-000000000000",`+
		`"control_location":"front-end","provider":"luks","cipher":"aes","key_size":256}`, string(all))
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Equal(t, "luks", string(provider))
	assert.Equal(t, http.StatusOK, cipherStatus)
	assert.Equal(t, "aes", string(cipher))
	assert.Contains(t, string(missing), "Volume "+missingSourceID+" could not be found.")
	assert.Contains(t, string(connection), `"encrypted":true`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L128-L150
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L225-L242
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L953-L975
func TestEncryptedVolumeRefusalWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	createType := func(body, encryption string) {
		var created struct {
			VolumeType struct {
				ID string `json:"id"`
			} `json:"volume_type"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/types", body,
			f.admin, http.StatusOK), &created))
		f.send(t, http.MethodPost, base+"/types/"+created.VolumeType.ID+"/encryption", encryption,
			f.admin, http.StatusOK)
	}
	create := func(typeName string, want int) []byte {
		return f.send(t, http.MethodPost, base+"/volumes",
			`{"volume":{"size":1,"volume_type":"`+typeName+`"}}`, f.admin, want)
	}
	const luks = `{"encryption":{"provider":"luks","control_location":"front-end","cipher":"aes"}}`
	createType(`{"volume_type":{"name":"secret"}}`, luks)
	createType(`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`, luks)
	createType(`{"volume_type":{"name":"uncipher"}}`,
		`{"encryption":{"provider":"luks","control_location":"front-end"}}`)

	multiattach := create("shared", http.StatusBadRequest)
	noCipher := create("uncipher", http.StatusBadRequest)
	var volume struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(create("secret", http.StatusAccepted), &volume))
	action := base + "/volumes/" + volume.Volume.ID + "/action"
	f.send(t, http.MethodPost, action, `{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)
	transfer := f.send(t, http.MethodPost, base+"/os-volume-transfer",
		`{"transfer":{"volume_id":"`+volume.Volume.ID+`"}}`, f.admin, http.StatusBadRequest)
	converted := f.send(t, http.MethodPost, action,
		`{"os-volume_upload_image":{"image_name":"copy","disk_format":"qcow2"}}`, f.admin, http.StatusBadRequest)
	var owned struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	ownedBase := volumePath + "/" + f.project + "/volumes"
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, ownedBase,
		`{"volume":{"size":1,"volume_type":"secret"}}`, f.owner, http.StatusAccepted), &owned))
	published := f.send(t, http.MethodPost, ownedBase+"/"+owned.Volume.ID+"/action",
		`{"os-volume_upload_image":{"image_name":"copy","disk_format":"qcow2","visibility":"public"}}`,
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.1"},
		http.StatusBadRequest)
	var uploaded struct {
		Upload struct {
			ImageID string `json:"image_id"`
		} `json:"os-volume_upload_image"`
	}
	shared := f.send(t, http.MethodPost, action,
		`{"os-volume_upload_image":{"image_name":"copy"}}`, f.admin, http.StatusBadRequest)
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, action,
		`{"os-volume_upload_image":{"image_name":"copy"}}`,
		map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.1"},
		http.StatusAccepted), &uploaded))
	image := f.send(t, http.MethodGet, "/image/v2/images/"+uploaded.Upload.ImageID, "", f.admin, http.StatusOK)

	assert.Contains(t, string(multiattach), "Invalid volume: Multiattach cannot be used with encrypted volumes.")
	assert.Contains(t, string(noCipher), "Invalid encryption spec")
	assert.Contains(t, string(transfer), "Invalid volume: transferring encrypted volume is not supported")
	assert.Contains(t, string(converted), "An encrypted volume uploaded as an image must use")
	assert.Contains(t, string(published), "An encrypted volume uploaded as an image must use")
	assert.Contains(t, string(shared), "Encrypted images must be created with visibility set to private.")
	assert.Contains(t, string(image), `"cinder_encryption_key_id":"00000000-0000-0000-0000-000000000000"`)
	assert.Contains(t, string(image), `"cinder_encryption_key_deletion_policy":"on_image_deletion"`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L81-L113
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_transfer.py#L83-L109
func TestEncryptedVolumeTransferWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	var volumeType struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/types", `{"volume_type":{"name":"secret"}}`,
		f.admin, http.StatusOK), &volumeType))
	f.send(t, http.MethodPost, base+"/types/"+volumeType.VolumeType.ID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end","cipher":"aes"}}`, f.admin, http.StatusOK)
	var volume struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/volumes",
		`{"volume":{"size":1,"volume_type":"secret"}}`, f.admin, http.StatusAccepted), &volume))
	id := volume.Volume.ID
	f.send(t, http.MethodPost, base+"/volumes/"+id+"/action", `{"os-reset_status":{"status":"available"}}`,
		f.admin, http.StatusAccepted)
	create := func(resource, field, version string, want int) []byte {
		headers := withVersion(f.admin, version)
		return f.send(t, http.MethodPost, base+"/"+resource,
			`{"transfer":{"volume_id":"`+id+`"`+field+`}}`, headers, want)
	}

	legacy := create("os-volume-transfer", "", "3.70", http.StatusBadRequest)
	older := create("volume-transfers", "", "3.69", http.StatusBadRequest)
	alone := create("volume-transfers", `,"no_snapshots":true`, "3.70", http.StatusBadRequest)
	accepted := create("volume-transfers", "", "3.70", http.StatusAccepted)

	assert.Contains(t, string(legacy), "Invalid volume: transferring encrypted volume is not supported")
	assert.Contains(t, string(older), "Invalid volume: transferring encrypted volume is not supported")
	assert.Contains(t, string(alone),
		"Invalid volume: transferring an encrypted volume without its snapshots is not supported")
	assert.Contains(t, string(accepted), `"auth_key"`)
}
