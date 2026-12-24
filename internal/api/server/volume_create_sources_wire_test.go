package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const missingSourceID = "00000000-0000-4000-8000-000000000047"

type createSourcesWire struct {
	t          *testing.T
	collection string
	auth       func(string) map[string]string
	send       func(method, path, body string, headers map[string]string) (int, http.Header, []byte)
}

func (w createSourcesWire) create(version, body string) (int, map[string]any, []byte) {
	w.t.Helper()
	status, headers, data := w.send(http.MethodPost, w.collection, body, w.auth(version))
	if version == "latest" {
		version = "3.71"
	}
	assert.Equal(w.t, "volume "+version, headers.Get("OpenStack-API-Version"))
	var decoded struct {
		Volume map[string]any `json:"volume"`
	}
	if status == http.StatusAccepted {
		require.NoError(w.t, json.Unmarshal(data, &decoded))
	}
	return status, decoded.Volume, data
}

func (w createSourcesWire) createdID(version, body string) string {
	w.t.Helper()
	status, volume, data := w.create(version, body)
	require.Equal(w.t, http.StatusAccepted, status, "%s", data)
	return volume["id"].(string)
}

func (w createSourcesWire) read(path string) map[string]any {
	w.t.Helper()
	status, _, data := w.send(http.MethodGet, path, "", w.auth("3.0"))
	require.Equal(w.t, http.StatusOK, status, "%s", data)
	var decoded map[string]map[string]any
	require.NoError(w.t, json.Unmarshal(data, &decoded))
	for _, value := range decoded {
		return value
	}
	return nil
}

type createSourceFault struct {
	name    string
	version string
	body    string
	status  int
	message string
}

func (w createSourcesWire) assertFaults(cases []createSourceFault) {
	w.t.Helper()
	for _, test := range cases {
		w.t.Run(test.name, func(t *testing.T) {
			status, _, data := w.create(test.version, test.body)

			kind := map[int]string{http.StatusBadRequest: "badRequest", http.StatusNotFound: "itemNotFound"}[test.status]
			assert.Equal(t, test.status, status)
			assert.JSONEq(t, `{"`+kind+`":{"code":`+strconv.Itoa(test.status)+`,"message":`+
				jsonString(t, test.message)+`}}`, string(data))
		})
	}
}

func newCreateSourcesWire(t *testing.T) (createSourcesWire, *gophercloud.ProviderClient, string) {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	return createSourcesWire{
		t:          t,
		collection: volumePath + "/" + projectID + "/volumes",
		auth: func(version string) map[string]string {
			return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
		},
		send: func(method, path, body string, headers map[string]string) (int, http.Header, []byte) {
			return request(t, instance, method, path, body, headers)
		},
	}, provider, volumePath + "/" + projectID
}

func (w createSourcesWire) control(path string) {
	w.t.Helper()
	status, _, data := w.send(http.MethodPut, path, "", map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(w.t, http.StatusNoContent, status, "%s", data)
}

func (w createSourcesWire) backup(project, volumeID string) string {
	w.t.Helper()
	status, _, data := w.send(http.MethodPost, project+"/backups",
		`{"backup":{"volume_id":"`+volumeID+`","force":true}}`, w.auth("3.0"))
	require.Equal(w.t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Backup struct {
			ID string `json:"id"`
		} `json:"backup"`
	}
	require.NoError(w.t, json.Unmarshal(data, &created))
	return created.Backup.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L79-L81
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L350-L359
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L443-L455
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L155-L223
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L446-L459
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/create_volume.py#L1163-L1210
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L645-L768
func TestVolumeCreateFromBackupByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	available := wire.backup(project, fixtureVolumeID)
	wire.control(backupControlPath(available, "complete-create"))
	largeVolume := wire.createdID("3.0", `{"volume":{"size":2}}`)
	wire.control(volumeCompleteCreatePath(largeVolume))
	large := wire.backup(project, largeVolume)
	wire.control(backupControlPath(large, "complete-create"))
	pending := wire.backup(project, fixtureVolumeID)

	wire.assertFaults([]createSourceFault{
		{"ignored before 3.47", "3.46", `{"volume":{"backup_id":"` + available + `"}}`, http.StatusBadRequest,
			"The server could not comply with the request since it is either malformed or otherwise incorrect."},
		{"invalid identifier", "3.47", `{"volume":{"backup_id":"nope"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute backup_id. Value: nope. 'nope' is not valid under any of the given schemas"},
		{"unknown backup", "3.47", `{"volume":{"backup_id":"` + missingSourceID + `"}}`, http.StatusNotFound,
			"Backup " + missingSourceID + " could not be found."},
		{"unavailable backup", "latest", `{"volume":{"backup_id":"` + pending + `"}}`, http.StatusBadRequest,
			"Invalid backup: Originating backup status must be one of 'available' values"},
		{"smaller than backup", "3.47", `{"volume":{"backup_id":"` + large + `","size":1}}`, http.StatusBadRequest,
			"Invalid input received: Volume size 1GB cannot be smaller than the backup size 2GB. " +
				"It must be >= backup size."},
		{"source volume before backup", "3.47",
			`{"volume":{"backup_id":"` + missingSourceID + `","source_volid":"` + missingSourceID + `"}}`,
			http.StatusNotFound, "Volume " + missingSourceID + " could not be found."},
		{"two sources", "3.47", `{"volume":{"backup_id":"` + available + `","source_volid":"` + fixtureVolumeID + `"}}`,
			http.StatusBadRequest, "Invalid input received: May specify only one of backup, imageRef, snapshot, source volume"},
	})

	t.Run("null backup", func(t *testing.T) {
		status, volume, data := wire.create("3.47", `{"volume":{"backup_id":null,"size":1}}`)

		require.Equal(t, http.StatusAccepted, status, "%s", data)
		assert.Equal(t, "creating", volume["status"])
	})

	for _, outcome := range []struct {
		action string
		volume string
	}{
		{"complete-restore", "available"},
		{"fail-restore", "error_restoring"},
	} {
		t.Run(outcome.action, func(t *testing.T) {
			status, volume, data := wire.create("3.47", `{"volume":{"backup_id":"`+large+`","name":"restored"}}`)
			require.Equal(t, http.StatusAccepted, status, "%s", data)
			id := volume["id"].(string)
			restoring := wire.read(project + "/backups/" + large)
			pendingVolume := wire.read(project + "/volumes/" + id)
			wire.control(backupControlPath(large, outcome.action))
			finished := wire.read(project + "/volumes/" + id)
			released := wire.read(project + "/backups/" + large)

			assert.Equal(t, "creating", volume["status"])
			assert.InDelta(t, 2, volume["size"], 0)
			assert.Equal(t, "restored", volume["name"])
			assert.Nil(t, volume["snapshot_id"])
			assert.Nil(t, volume["source_volid"])
			assert.Equal(t, "restoring", restoring["status"])
			assert.Equal(t, "creating", pendingVolume["status"])
			assert.Equal(t, outcome.volume, finished["status"])
			assert.Equal(t, "available", released["status"])
			if outcome.volume == "available" {
				assert.Equal(t, map[string]any{"src_backup_id": large}, finished["metadata"])
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L325-L348
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L432-L455
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/image/glance.py#L709-L741
func TestVolumeCreateFromComputeSnapshotImageByMicroversionWire(t *testing.T) {
	wire, provider, project := newCreateSourcesWire(t)
	status, _, data := wire.send(http.MethodPost, project+"/snapshots",
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, wire.auth("3.0"))
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	snapshotID := created.Snapshot.ID
	wire.control(snapshotControlPath(snapshotID, "complete-create"))
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	image := func(mapping string) string {
		t.Helper()
		created, err := images.Create(t.Context(), imageClient, images.CreateOpts{
			Name: "nova snapshot", ContainerFormat: "bare", DiskFormat: "raw",
		}).Extract()
		require.NoError(t, err)
		_, err = images.Update(t.Context(), imageClient, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: images.AddOp, Name: "block_device_mapping", Value: mapping},
		}).Extract()
		require.NoError(t, err)
		return created.ID
	}
	novaImage := image(`[{"source_type": "snapshot", "boot_index": 0, "snapshot_id": "` + snapshotID + `"}]`)
	missingImage := image(`[{"source_type": "snapshot", "boot_index": 0, "snapshot_id": "` + missingSourceID + `"}]`)
	unnamedImage := image(`[{"source_type": "snapshot", "boot_index": 0}]`)
	dataImage := image(`[{"source_type": "snapshot", "boot_index": 1, "snapshot_id": "` + snapshotID + `"}]`)
	malformedImage := image(`[{"source_type": "snapshot",`)
	ref := func(imageID, extra string) string {
		return `{"volume":{"imageRef":"` + imageID + `"` + extra + `}}`
	}

	wire.assertFaults([]createSourceFault{
		{"image without size before 3.46", "3.45", ref(novaImage, ""), http.StatusBadRequest,
			"The server could not comply with the request since it is either malformed or otherwise incorrect."},
		{"queued image before 3.46", "3.45", ref(novaImage, `,"size":1`), http.StatusBadRequest,
			"Invalid input received: Image " + novaImage + " is not active."},
		{"missing boot snapshot", "3.46", ref(missingImage, ""), http.StatusNotFound,
			"Nova specific image is found, but boot volume snapshot id:" + missingSourceID + " not found."},
		{"unnamed boot snapshot", "3.46", ref(unnamedImage, ""), http.StatusNotFound,
			"Nova specific image is found, but boot volume snapshot id:None not found."},
		{"requested snapshot first", "3.46", ref(missingImage, `,"snapshot_id":"`+missingSourceID+`"`),
			http.StatusNotFound, "Snapshot " + missingSourceID + " could not be found."},
		{"malformed mapping", "3.46", ref(malformedImage, ""), http.StatusBadRequest,
			"Invalid image identifier or unable to access requested image."},
		{"data image without size", "3.46", ref(dataImage, ""), http.StatusBadRequest,
			"The server could not comply with the request since it is either malformed or otherwise incorrect."},
		{"queued data image", "3.46", ref(dataImage, `,"size":1`), http.StatusBadRequest,
			"Invalid input received: Image " + dataImage + " is not active."},
		{"snapshot image and source volume", "3.46", ref(novaImage, `,"source_volid":"`+fixtureVolumeID+`"`),
			http.StatusBadRequest, "Invalid input received: May specify only one of backup, imageRef, snapshot, source volume"},
	})

	for _, test := range []struct {
		name    string
		version string
		extra   string
		size    float64
	}{
		{"inherited size", "3.46", "", 1},
		{"requested size", "latest", `,"size":2`, 2},
		{"replaces requested snapshot", "3.46", `,"snapshot_id":"` + snapshotID + `"`, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, volume, data := wire.create(test.version, ref(novaImage, test.extra))
			require.Equal(t, http.StatusAccepted, status, "%s", data)
			read := wire.read(project + "/volumes/" + volume["id"].(string))

			assert.Equal(t, snapshotID, volume["snapshot_id"])
			assert.InDelta(t, test.size, volume["size"], 0)
			assert.Equal(t, "creating", volume["status"])
			assert.Equal(t, snapshotID, read["snapshot_id"])
			assert.NotContains(t, read, "volume_image_metadata")
		})
	}
}
