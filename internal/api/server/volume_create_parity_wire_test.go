package server_test

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	invalidImageRefMessage   = "Invalid image identifier or unable to access requested image."
	notCompliedCreateMessage = "The server could not comply with the request since it is either malformed or " +
		"otherwise incorrect."
	multiattachRemovedMessage = "multiattach parameter has been removed. The default behavior is to use " +
		"multiattach enabled volume types. Contact your administrator to create a multiattach enabled volume " +
		"type and use it to create multiattach volumes."
)

func createNamedWireImage(t *testing.T, w createSourcesWire, name string, properties map[string]string) string {
	t.Helper()
	fields := map[string]string{"name": name, "container_format": "bare", "disk_format": "qcow2"}
	for key, value := range properties {
		fields[key] = value
	}
	encoded, err := json.Marshal(fields)
	require.NoError(t, err)
	status, _, data := w.send(http.MethodPost, imagesPath, string(encoded), w.auth("3.0"))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.ID
}

func uploadWireImage(t *testing.T, w createSourcesWire, imageID string, payload []byte) {
	t.Helper()
	headers := w.auth("3.0")
	headers["Content-Type"] = "application/octet-stream"
	status, _, data := w.send(http.MethodPut, imagesPath+"/"+imageID+"/file", string(payload), headers)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L282-L323
func TestVolumeCreateResolvesImageReferenceWire(t *testing.T) {
	wire, _, _ := newCreateSourcesWire(t)
	named := createNamedWireImage(t, wire, "boot/disk", nil)
	uploadWireImage(t, wire, named, qcow2Bytes())
	createNamedWireImage(t, wire, "twin", nil)
	createNamedWireImage(t, wire, "twin", nil)

	for _, test := range []struct{ name, fields, imageID string }{
		{"URL", `"imageRef":"http://glance.example/v2/images/` + fixtureImageID + `"`, fixtureImageID},
		{"name", `"imageRef":"fixture-image"`, fixtureImageID},
		{"alias field", `"image_id":"fixture-image"`, fixtureImageID},
		{"name with a slash", `"imageRef":"boot/disk"`, named},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := wire.createdID("3.0", `{"volume":{"size":2,`+test.fields+`}}`)
			wire.control(volumeCompleteCreatePath(id))

			metadata := wire.read(wire.collection + "/" + id)["volume_image_metadata"].(map[string]any)
			assert.Equal(t, test.imageID, metadata["image_id"])
		})
	}

	wire.assertFaults([]createSourceFault{
		{"unknown name", "3.0", `{"volume":{"size":2,"imageRef":"disk"}}`, http.StatusBadRequest, invalidImageRefMessage},
		{"empty reference", "3.0", `{"volume":{"size":2,"imageRef":""}}`, http.StatusBadRequest, invalidImageRefMessage},
	})
	status, _, data := wire.create("3.0", `{"volume":{"size":2,"imageRef":"twin"}}`)
	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":`+
		`"Multiple matches found for 'twin', use an ID to be more specific."}}`, string(data))
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L395-L467
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L243-L272
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L446-L489
func TestVolumeCreateChecksSourcesBeforeFieldsWire(t *testing.T) {
	wire, _, _ := newCreateSourcesWire(t)

	wire.assertFaults([]createSourceFault{
		{"unknown type", "3.0", `{"volume":{"volume_type":"absent"}}`, http.StatusNotFound,
			"Volume type with name absent could not be found."},
		{"unknown type with a removed parameter", "3.0",
			`{"volume":{"volume_type":"absent","size":1,"multiattach":true}}`, http.StatusNotFound,
			"Volume type with name absent could not be found."},
		{"unknown snapshot in another zone", "3.0",
			`{"volume":{"snapshot_id":"` + missingSourceID + `","availability_zone":"elsewhere"}}`, http.StatusNotFound,
			"Snapshot " + missingSourceID + " could not be found."},
		{"unknown source with an unknown image", "3.0",
			`{"volume":{"source_volid":"` + missingSourceID + `","imageRef":"absent"}}`, http.StatusNotFound,
			"Volume " + missingSourceID + " could not be found."},
		{"unknown image before a removed parameter", "3.0",
			`{"volume":{"imageRef":"absent","multiattach":true}}`, http.StatusBadRequest, invalidImageRefMessage},
		{"removed parameter before the missing size", "3.0", `{"volume":{"multiattach":true}}`,
			http.StatusBadRequest, multiattachRemovedMessage},
		{"missing size before the zone", "3.0", `{"volume":{"availability_zone":"elsewhere"}}`,
			http.StatusBadRequest, notCompliedCreateMessage},
		{"exclusive sources before the zone", "3.0",
			`{"volume":{"source_volid":"` + fixtureVolumeID + `","imageRef":"` + fixtureImageID +
				`","availability_zone":"elsewhere"}}`, http.StatusBadRequest,
			"Invalid input received: May specify only one of backup, imageRef, snapshot, source volume"},
		{"zone", "3.0", `{"volume":{"size":1,"availability_zone":"elsewhere"}}`, http.StatusBadRequest,
			"Availability zone 'elsewhere' is invalid."},
	})
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L325-L348
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L433-L441
func TestVolumeCreateReadsImageSnapshotBefore346Wire(t *testing.T) {
	wire, _, _ := newCreateSourcesWire(t)
	image := createNamedWireImage(t, wire, "nova snapshot", map[string]string{
		"block_device_mapping": `[{"source_type":"snapshot","boot_index":0,"snapshot_id":"` + missingSourceID + `"}]`,
	})

	wire.assertFaults([]createSourceFault{
		{"missing boot snapshot", "3.45", `{"volume":{"size":1,"imageRef":"` + image + `"}}`, http.StatusNotFound,
			"Nova specific image is found, but boot volume snapshot id:" + missingSourceID + " not found."},
	})
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L1128-L1135
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/image/image_utils.py#L1247-L1260
func TestVolumeCreateChecksImageVirtualSizeWire(t *testing.T) {
	wire, _, _ := newCreateSourcesWire(t)
	image := createNamedWireImage(t, wire, "sparse", nil)
	payload := qcow2Bytes()
	binary.BigEndian.PutUint64(payload[24:32], 2<<30+1)
	uploadWireImage(t, wire, image, payload)

	wire.assertFaults([]createSourceFault{
		{"too small", "3.0", `{"volume":{"size":2,"imageRef":"` + image + `"}}`, http.StatusBadRequest,
			"Image " + image + " is unacceptable: Image virtual size is 3GB and doesn't fit in a volume of size 2GB."},
	})
	wire.createdID("3.0", `{"volume":{"size":3,"imageRef":"`+image+`"}}`)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L571-L597
func TestVolumeFromBootableSnapshotStartsBootableWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	sourceID := wire.createdID("3.0", `{"volume":{"size":1,"imageRef":"`+fixtureImageID+`"}}`)
	wire.control(volumeCompleteCreatePath(sourceID))
	status, _, data := wire.send(http.MethodPost, project+"/snapshots",
		`{"snapshot":{"volume_id":"`+sourceID+`"}}`, wire.auth("3.0"))
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	var snapshot struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(data, &snapshot))
	wire.control(snapshotControlPath(snapshot.Snapshot.ID, "complete-create"))

	status, created, data := wire.create("3.0", `{"volume":{"snapshot_id":"`+snapshot.Snapshot.ID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	pending := wire.read(wire.collection + "/" + created["id"].(string))

	assert.Equal(t, "true", created["bootable"])
	assert.Equal(t, "creating", pending["status"])
	assert.Equal(t, "true", pending["bootable"])
	assert.NotContains(t, pending, "volume_image_metadata")
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L166-L196
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L298-L317
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L822-L828
func TestVolumeCreateRefusesTypeOfAnotherBackendWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project
	typeID := func(name, specs string) string {
		return createWireVolumeType(t, f, `{"volume_type":{"name":"`+name+`","extra_specs":`+specs+`}}`)
	}
	first := typeID("first", `{"volume_backend_name":"sandstack"}`)
	second := typeID("second", `{"volume_backend_name":"sandstack"}`)
	unnamed := typeID("unnamed", `{}`)
	identifier := func(data []byte, field string) string {
		var decoded map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		return decoded[field]["id"].(string)
	}
	create := func(source, volumeType string, want int) []byte {
		return f.send(t, http.MethodPost, base+"/volumes",
			`{"volume":{"size":1,`+source+`"volume_type":"`+volumeType+`"}}`, f.owner, want)
	}
	sourceID := identifier(create("", first, http.StatusAccepted), "volume")
	completeVolumeControl(t, f, volumeCompleteCreatePath(sourceID))
	snapshotID := identifier(f.send(t, http.MethodPost, base+"/snapshots",
		`{"snapshot":{"volume_id":"`+sourceID+`"}}`, f.owner, http.StatusAccepted), "snapshot")
	completeVolumeControl(t, f, snapshotControlPath(snapshotID, "complete-create"))
	fromVolume, fromSnapshot := `"source_volid":"`+sourceID+`",`, `"snapshot_id":"`+snapshotID+`",`

	cloneRefusal := create(fromVolume, unnamed, http.StatusBadRequest)
	snapshotRefusal := create(fromSnapshot, unnamed, http.StatusBadRequest)
	create(fromVolume, first, http.StatusAccepted)
	create(fromVolume, second, http.StatusAccepted)
	create(fromSnapshot, second, http.StatusAccepted)

	prefix := `{"badRequest":{"code":400,"message":"Invalid input received: Invalid volume_type provided: ` + unnamed +
		` (requested type is not compatible; `
	assert.JSONEq(t, prefix+`either match source volume, or omit type argument)."}}`, string(cloneRefusal))
	assert.JSONEq(t, prefix+`recommend omitting the type argument)."}}`, string(snapshotRefusal))

	f.send(t, http.MethodPut, volumePath+"/"+f.adminProject+"/os-services/disable-log-reason",
		`{"binary":"cinder-volume","host":"sandstack@sandstack","disabled_reason":"upgrade"}`, f.admin, http.StatusOK)
	create(fromVolume, unnamed, http.StatusAccepted)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L462-L474
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/exception.py#L176-L178
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/message/message_field.py#L91-L93
func TestUnmanageRefusesEncryptedVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	typeID := createWireVolumeType(t, f, `{"volume_type":{"name":"locked"}}`)
	f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types/"+typeID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`,
		f.admin, http.StatusOK)
	collection := volumePath + "/" + f.adminProject
	data := f.send(t, http.MethodPost, collection+"/volumes", `{"volume":{"size":1,"volume_type":"locked"}}`,
		f.admin, http.StatusAccepted)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(data, &created))

	refused := f.send(t, http.MethodPost, collection+"/volumes/"+created.Volume.ID+"/action", `{"os-unmanage":{}}`,
		f.admin, http.StatusBadRequest)

	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Unacceptable parameters."}}`, string(refused))
	var listed struct {
		Messages []wireUserMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, collection+"/messages", "", map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3",
	}, http.StatusOK), &listed))
	require.Len(t, listed.Messages, 1)
	assert.Equal(t, created.Volume.ID, listed.Messages[0].ResourceUUID)
	assert.Equal(t, "VOLUME_VOLUME_006_008", listed.Messages[0].EventID)
	assert.Equal(t, "unmanage volume:Unmanaging encrypted volumes is not supported.", listed.Messages[0].UserMessage)
	f.send(t, http.MethodGet, collection+"/volumes/"+created.Volume.ID, "", f.admin, http.StatusOK)
}
