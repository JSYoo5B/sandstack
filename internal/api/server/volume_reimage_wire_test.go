package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumeReimageControlPath(id, action string) string {
	return "/_sandstack/volume/volumes/" + id + "/" + action
}

type reimageImages struct {
	t      *testing.T
	client *gophercloud.ServiceClient
}

func newReimageImages(t *testing.T, provider *gophercloud.ProviderClient) reimageImages {
	t.Helper()
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	return reimageImages{t: t, client: client}
}

func (i reimageImages) create(opts images.CreateOpts, data []byte, properties map[string]string) string {
	i.t.Helper()
	opts.ContainerFormat, opts.DiskFormat = "bare", "raw"
	created, err := images.Create(i.t.Context(), i.client, opts).Extract()
	require.NoError(i.t, err)
	for name, value := range properties {
		_, err = images.Update(i.t.Context(), i.client, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: images.AddOp, Name: name, Value: value},
		}).Extract()
		require.NoError(i.t, err)
	}
	if data != nil {
		require.NoError(i.t, imagedata.Upload(i.t.Context(), i.client, created.ID, bytes.NewReader(data)).ExtractErr())
	}
	return created.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L335-L391
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_actions.py#L244-L259
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2699-L2751
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L1101-L1135
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L5398-L5462
func TestVolumeReimageByMicroversionWire(t *testing.T) {
	wire, provider, project := newCreateSourcesWire(t)
	imageStore := newReimageImages(t, provider)
	volume := project + "/volumes/" + fixtureVolumeID
	queued := imageStore.create(images.CreateOpts{Name: "queued"}, nil, nil)
	largeDisk := imageStore.create(images.CreateOpts{Name: "large", MinDisk: 2}, []byte("data"), nil)
	fresh := imageStore.create(images.CreateOpts{Name: "fresh"}, []byte("fresh data"), nil)
	novaSnapshot := imageStore.create(images.CreateOpts{Name: "nova"}, nil, map[string]string{
		"block_device_mapping": `[{"source_type": "snapshot", "boot_index": 0, "volume_size": 2}]`,
	})
	missingSnapshot := imageStore.create(images.CreateOpts{Name: "nova missing"}, nil, map[string]string{
		"block_device_mapping": `[{"source_type": "snapshot", "boot_index": 0, "volume_size": 1, ` +
			`"snapshot_id": "` + missingSourceID + `"}]`,
	})
	malformed := imageStore.create(images.CreateOpts{Name: "nova malformed"}, nil, map[string]string{
		"block_device_mapping": `[{"source_type": "snapshot",`,
	})
	reimage := func(version, body string) (int, []byte) {
		status, _, data := wire.send(http.MethodPost, volume+"/action", body, wire.auth(version))
		return status, data
	}
	action := func(imageID, extra string) string {
		return `{"os-reimage":{"image_id":"` + imageID + `"` + extra + `}}`
	}
	read := func() map[string]any {
		return wire.read(volume)
	}
	before := read()

	for _, test := range []struct {
		name, version, body string
		status              int
		message             string
	}{
		{"before 3.68", "3.67", action(fresh, ""), http.StatusNotFound, "The resource could not be found."},
		{"missing image id", "3.68", `{"os-reimage":{}}`, http.StatusBadRequest,
			"Invalid input for field/attribute os-reimage. Value: {}. 'image_id' is a required property"},
		{"invalid image id", "3.68", action("nope", ""), http.StatusBadRequest,
			"Invalid input for field/attribute image_id. Value: nope. 'nope' is not a 'uuid'"},
		{"invalid reserved flag", "3.68", action(fresh, `,"reimage_reserved":"maybe"`), http.StatusBadRequest,
			"Invalid input for field/attribute reimage_reserved. Value: maybe. 'maybe' is not one of " +
				"[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', " +
				"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"},
		{"unknown image", "3.68", action(missingSourceID, ""), http.StatusNotFound,
			"Image " + missingSourceID + " could not be found."},
		{"oversized boot snapshot", "3.68", action(novaSnapshot, ""), http.StatusBadRequest,
			"Volume size must be greater than the image size. (Image: 2, Volume: 1)."},
		{"missing boot snapshot", "3.68", action(missingSnapshot, ""), http.StatusNotFound,
			"Nova specific image is found, but boot volume snapshot id:" + missingSourceID + " not found."},
		{"malformed mapping", "3.68", action(malformed, ""), http.StatusInternalServerError,
			"The server has either erred or is incapable of performing\r\nthe requested operation.\r\n"},
		{"queued image", "3.68", action(queued, ""), http.StatusBadRequest,
			"Invalid input received: Image " + queued + " is not active."},
		{"minimum disk", "3.68", action(largeDisk, ""), http.StatusBadRequest,
			"Invalid input received: Volume size 1GB cannot be smaller than the image minDisk size 2GB."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := reimage(test.version, test.body)

			kind := map[int]string{
				http.StatusBadRequest: "badRequest", http.StatusNotFound: "itemNotFound",
				http.StatusInternalServerError: "computeFault",
			}[test.status]
			assert.Equal(t, test.status, status)
			assert.JSONEq(t, `{"`+kind+`":{"code":`+strconv.Itoa(test.status)+`,"message":`+
				jsonString(t, test.message)+`}}`, string(data))
			assert.Equal(t, "available", read()["status"])
		})
	}
	assert.Equal(t, before["bootable"], read()["bootable"])

	status, data := reimage("3.68", action(fresh, `,"reimage_reserved":"yes"`))
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	downloading := read()
	retry, retryData := reimage("3.68", action(fresh, ""))
	wire.control(volumeReimageControlPath(fixtureVolumeID, "complete-reimage"))
	restored := read()

	assert.Empty(t, data)
	assert.Equal(t, "downloading", downloading["status"])
	assert.Equal(t, http.StatusBadRequest, retry)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: Volume `+fixtureVolumeID+
		` status must be available or error, but current status is downloading."}}`,
		string(retryData))
	assert.Equal(t, "available", restored["status"])
	assert.Equal(t, "true", restored["bootable"])
	require.IsType(t, map[string]any{}, restored["volume_image_metadata"])
	assert.Equal(t, fresh, restored["volume_image_metadata"].(map[string]any)["image_id"])
	assert.Equal(t, "fresh", restored["volume_image_metadata"].(map[string]any)["image_name"])

	status, _, body := wire.send(http.MethodPut, volumeReimageControlPath(fixtureVolumeID, "complete-reimage"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	assert.Equal(t, http.StatusConflict, status, "%s", body)

	status, data = reimage("3.68", action(fixtureImageID, ""))
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	wire.control(volumeReimageControlPath(fixtureVolumeID, "fail-reimage"))
	assert.Equal(t, "error", read()["status"])
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_actions.py#L340-L359
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2699-L2725
func TestVolumeReimageStatusAndPolicyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	at := func(headers map[string]string) map[string]string {
		versioned := map[string]string{"OpenStack-API-Version": "volume 3.68"}
		for name, value := range headers {
			versioned[name] = value
		}
		return versioned
	}
	body := fmt.Sprintf(`{"os-reimage":{"image_id":%q}}`, fixtureImageID)

	unknown := f.send(t, http.MethodPost, volume+"/action",
		fmt.Sprintf(`{"os-reimage":{"image_id":%q}}`, missingSourceID), at(f.reader), http.StatusNotFound)
	refused := f.send(t, http.MethodPost, volume+"/action", body, at(f.reader), http.StatusForbidden)
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/attachments",
		fmt.Sprintf(`{"attachment":{"instance_uuid":%q,"volume_uuid":%q}}`, fixtureServerID, fixtureVolumeID),
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.27"},
		http.StatusOK)
	refusedReserved := f.send(t, http.MethodPost, volume+"/action", body, at(f.reader), http.StatusForbidden)
	reserved := f.send(t, http.MethodPost, volume+"/action", body, at(f.owner), http.StatusBadRequest)
	f.send(t, http.MethodPost, volume+"/action",
		fmt.Sprintf(`{"os-reimage":{"image_id":%q,"reimage_reserved":true}}`, fixtureImageID),
		at(f.owner), http.StatusAccepted)
	var detail struct {
		Volume map[string]any `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK), &detail))

	assert.Contains(t, string(unknown), "Image "+missingSourceID+" could not be found.")
	assertCinderPolicyRefusal(t, refused, "volume:reimage")
	assertCinderPolicyRefusal(t, refusedReserved, "volume:reimage_reserved")
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: Volume `+fixtureVolumeID+
		` status must be available or error, but current status is reserved."}}`, string(reserved))
	assert.Equal(t, "downloading", detail.Volume["status"])
}
