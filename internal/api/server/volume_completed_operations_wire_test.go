package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const completedFixtureImageID = "962a0750-d2e0-4400-88e0-a9ad35758eac"

type completedOperationsWire struct {
	t        *testing.T
	instance *httptest.Server
	token    string
	admin    string
	project  string

	adminProject string
}

func startCompletingServer(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.CompleteVolumeOperations = true
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

func newCompletedOperationsWire(t *testing.T) completedOperationsWire {
	t.Helper()
	instance := startCompletingServer(t)
	provider := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "")
	require.NotNil(t, admin.Project)
	return completedOperationsWire{
		t: t, instance: instance, token: provider.Token(), admin: admin.ID,
		project:      volumePath + "/" + volumeProjectID(t, provider),
		adminProject: volumePath + "/" + admin.Project.ID,
	}
}

func (w completedOperationsWire) send(token, method, path, body string, want int) map[string]any {
	w.t.Helper()
	status, _, data := request(w.t, w.instance, method, path, body,
		map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.68"})
	require.Equal(w.t, want, status, "%s", data)
	var decoded map[string]any
	if len(data) > 0 {
		require.NoError(w.t, json.Unmarshal(data, &decoded))
	}
	return decoded
}

func (w completedOperationsWire) post(path, body string) map[string]any {
	w.t.Helper()
	return w.send(w.token, http.MethodPost, w.project+path, body, http.StatusAccepted)
}

func (w completedOperationsWire) get(path, key string) map[string]any {
	w.t.Helper()
	return w.send(w.token, http.MethodGet, w.project+path, "", http.StatusOK)[key].(map[string]any)
}

func (w completedOperationsWire) volume(id string) map[string]any {
	w.t.Helper()
	return w.get("/volumes/"+id, "volume")
}

func (w completedOperationsWire) create(fields string) string {
	w.t.Helper()
	created := w.post("/volumes", `{"volume":{`+fields+`}}`)["volume"].(map[string]any)
	assert.Equal(w.t, "creating", created["status"])
	return created["id"].(string)
}

func (w completedOperationsWire) snapshot() string {
	w.t.Helper()
	created := w.post("/snapshots", `{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`)["snapshot"].(map[string]any)
	assert.Equal(w.t, "creating", created["status"])
	return created["id"].(string)
}

func (w completedOperationsWire) backup(extra string) string {
	w.t.Helper()
	body := `{"backup":{"volume_id":"` + fixtureVolumeID + `"` + extra + `}}`
	return w.post("/backups", body)["backup"].(map[string]any)["id"].(string)
}

func (w completedOperationsWire) assertAvailable(path, key string) map[string]any {
	w.t.Helper()
	resource := w.get(path, key)
	assert.Equal(w.t, "available", resource["status"])
	return resource
}

func (w completedOperationsWire) assertRestored(backupID, volumeID string) {
	w.t.Helper()
	w.assertAvailable("/volumes/"+volumeID, "volume")
	w.assertAvailable("/backups/"+backupID, "backup")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L5398-L5462
func TestCompletedVolumeOperationsWire(t *testing.T) {
	for _, test := range []struct {
		name string
		run  func(completedOperationsWire)
	}{
		{"blank volume", func(w completedOperationsWire) {
			id := w.create(`"size":1`)

			volume := w.assertAvailable("/volumes/"+id, "volume")
			assert.NotNil(w.t, volume["updated_at"])
		}},
		{"volume from image", func(w completedOperationsWire) {
			id := w.create(`"size":1,"imageRef":"` + completedFixtureImageID + `"`)

			volume := w.assertAvailable("/volumes/"+id, "volume")
			assert.Equal(w.t, "true", volume["bootable"])
			assert.Contains(w.t, volume["volume_image_metadata"], "image_id")
		}},
		{"volume from snapshot", func(w completedOperationsWire) {
			id := w.create(`"snapshot_id":"` + w.snapshot() + `"`)

			w.assertAvailable("/volumes/"+id, "volume")
		}},
		{"volume from volume", func(w completedOperationsWire) {
			id := w.create(`"source_volid":"` + fixtureVolumeID + `"`)

			w.assertAvailable("/volumes/"+id, "volume")
		}},
		{"volume from backup", func(w completedOperationsWire) {
			backupID := w.backup("")

			id := w.create(`"backup_id":"` + backupID + `"`)

			w.assertRestored(backupID, id)
		}},
		{"volume in a group", func(w completedOperationsWire) {
			groupType := w.send(w.admin, http.MethodPost, w.adminProject+"/group_types",
				`{"group_type":{"name":"completed"}}`, http.StatusAccepted)["group_type"].(map[string]any)["id"].(string)
			volumeType := w.send(w.token, http.MethodGet, w.project+"/types/default", "",
				http.StatusOK)["volume_type"].(map[string]any)["id"].(string)
			group := w.post("/groups", `{"group":{"group_type":"`+groupType+`","volume_types":["`+
				volumeType+`"]}}`)["group"].(map[string]any)["id"].(string)

			id := w.create(`"size":1,"group_id":"` + group + `","volume_type":"` + volumeType + `"`)

			w.assertAvailable("/volumes/"+id, "volume")
		}},
		{"extend", func(w completedOperationsWire) {
			w.post("/volumes/"+fixtureVolumeID+"/action", `{"os-extend":{"new_size":3}}`)

			volume := w.assertAvailable("/volumes/"+fixtureVolumeID, "volume")
			usage := w.get("/limits", "limits")["absolute"].(map[string]any)
			assert.EqualValues(w.t, 3, volume["size"])
			assert.EqualValues(w.t, 3, usage["totalGigabytesUsed"])
		}},
		{"snapshot", func(w completedOperationsWire) {
			id := w.snapshot()

			w.assertAvailable("/snapshots/"+id, "snapshot")
		}},
		{"backup", func(w completedOperationsWire) {
			id := w.backup("")

			backup := w.assertAvailable("/backups/"+id, "backup")
			w.assertAvailable("/volumes/"+fixtureVolumeID, "volume")
			assert.EqualValues(w.t, 1, backup["size"])
		}},
		{"snapshot backup", func(w completedOperationsWire) {
			snapshotID := w.snapshot()

			id := w.backup(`,"snapshot_id":"` + snapshotID + `"`)

			w.assertAvailable("/backups/"+id, "backup")
			w.assertAvailable("/snapshots/"+snapshotID, "snapshot")
		}},
		{"restore to a new volume", func(w completedOperationsWire) {
			id := w.backup("")

			restore := w.post("/backups/"+id+"/restore", `{"restore":{}}`)["restore"].(map[string]any)

			w.assertRestored(id, restore["volume_id"].(string))
		}},
		{"restore to an existing volume", func(w completedOperationsWire) {
			id := w.backup("")

			w.post("/backups/"+id+"/restore", `{"restore":{"volume_id":"`+fixtureVolumeID+`"}}`)

			w.assertRestored(id, fixtureVolumeID)
		}},
		{"migrate", func(w completedOperationsWire) {
			path := w.adminProject + "/volumes/" + fixtureVolumeID

			w.send(w.admin, http.MethodPost, path+"/action",
				`{"os-migrate_volume":{"host":"sandstack@sandstack","lock_volume":true}}`, http.StatusAccepted)

			volume := w.send(w.admin, http.MethodGet, path, "", http.StatusOK)["volume"].(map[string]any)
			assert.Equal(w.t, "available", volume["status"])
			assert.Equal(w.t, "success", volume["os-vol-mig-status-attr:migstat"])
		}},
		{"reimage", func(w completedOperationsWire) {
			w.post("/volumes/"+fixtureVolumeID+"/action",
				`{"os-reimage":{"image_id":"`+completedFixtureImageID+`"}}`)

			volume := w.assertAvailable("/volumes/"+fixtureVolumeID, "volume")
			assert.Equal(w.t, "true", volume["bootable"])
		}},
		{"unhostable type still fails", func(w completedOperationsWire) {
			w.send(w.admin, http.MethodPost, w.adminProject+"/types",
				`{"volume_type":{"name":"nowhere","extra_specs":{"volume_backend_name":"missing"}}}`, http.StatusOK)

			id := w.create(`"size":1,"volume_type":"nowhere"`)

			assert.Equal(w.t, "error", w.volume(id)["status"])
		}},
		{"an earlier fault wins", func(w completedOperationsWire) {
			status, _, data := request(w.t, w.instance, http.MethodPut,
				"/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault", "",
				map[string]string{"X-SandStack-Admin-Token": adminToken})
			require.Equal(w.t, http.StatusNoContent, status, "%s", data)

			w.send(w.token, http.MethodPost, w.project+"/volumes/"+fixtureVolumeID+"/action",
				`{"os-extend":{"new_size":2}}`, http.StatusBadRequest)
			w.post("/volumes/"+fixtureVolumeID+"/action",
				`{"os-reimage":{"image_id":"`+completedFixtureImageID+`"}}`)

			assert.Equal(w.t, "error", w.volume(fixtureVolumeID)["status"])
		}},
		{"reset keeps the option", func(w completedOperationsWire) {
			status, _, data := request(w.t, w.instance, http.MethodPost, "/_sandstack/reset", "",
				map[string]string{"X-SandStack-Admin-Token": adminToken})
			require.Equal(w.t, http.StatusNoContent, status, "%s", data)
			w.token = authenticate(w.t, w.instance).Token()

			id := w.create(`"size":1`)

			w.assertAvailable("/volumes/"+id, "volume")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.run(newCompletedOperationsWire(t))
		})
	}
}

func TestGophercloudWaitsForCompletedVolumeOperations(t *testing.T) {
	instance := startCompletingServer(t)
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	volume, err := volumes.Create(ctx, storage, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	require.NoError(t, volumes.WaitForStatus(ctx, storage, volume.ID, "available"))
	snapshot, err := snapshots.Create(ctx, storage, snapshots.CreateOpts{VolumeID: volume.ID}).Extract()
	require.NoError(t, err)

	assert.Equal(t, "creating", volume.Status)
	assert.NoError(t, snapshots.WaitForStatus(ctx, storage, snapshot.ID, "available"))
}

func TestVolumeOperationsStayHeldByDefaultWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)

	id := wire.createdID("3.0", `{"volume":{"size":1}}`)

	assert.Equal(t, "creating", wire.read(project + "/volumes/" + id)["status"])
}
