package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/manageablevolumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const manageVolumeBody = `{"volume":{"host":"sandstack@sandstack#sandstack","ref":{"source-name":"lv"},` +
	`"name":" adopted ","metadata":{"a":"b"},"bootable":true}}`

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_manage.py#L46-L173
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_manage.py#L44-L107
func TestAcceptedManageRequestsWaitForControlsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	object := func(method, path, body, key string, want int) map[string]any {
		t.Helper()
		var decoded map[string]map[string]any
		headers := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.68"}
		require.NoError(t, json.Unmarshal(f.send(t, method, base+path, body, headers, want), &decoded))
		return decoded[key]
	}
	control := func(path string) {
		t.Helper()
		completeVolumeControl(t, f, "/_sandstack/volume/"+path)
	}

	volume := object(http.MethodPost, "/os-volume-manage", manageVolumeBody, "volume", http.StatusAccepted)
	id := volume["id"].(string)

	assert.Equal(t, "creating", volume["status"])
	assert.EqualValues(t, 0, volume["size"])
	assert.Equal(t, "adopted", volume["name"])
	assert.Equal(t, "true", volume["bootable"])
	control("volumes/" + id + "/complete-create")
	completed := object(http.MethodGet, "/volumes/"+id, "", "volume", http.StatusOK)
	assert.Equal(t, "available", completed["status"])
	assert.EqualValues(t, 1, completed["size"])

	snapshot := object(http.MethodPost, "/os-snapshot-manage",
		`{"snapshot":{"volume_id":"`+id+`","ref":"lv","name":"kept"}}`, "snapshot", http.StatusAccepted)
	assert.Equal(t, "creating", snapshot["status"])
	control("snapshots/" + snapshot["id"].(string) + "/complete-create")
	kept := object(http.MethodGet, "/snapshots/"+snapshot["id"].(string), "", "snapshot", http.StatusOK)
	assert.Equal(t, "available", kept["status"])
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L663-L715
func TestCompletedManageOfUnknownReferenceEndsInErrorWire(t *testing.T) {
	w := newCompletedOperationsWire(t)

	volume := w.asAdmin(http.MethodPost, "/os-volume-manage", manageVolumeBody,
		http.StatusAccepted)["volume"].(map[string]any)
	id := volume["id"].(string)
	source := w.create(`"size":1`)
	snapshot := w.asAdmin(http.MethodPost, "/os-snapshot-manage",
		`{"snapshot":{"volume_id":"`+source+`","ref":{}}}`, http.StatusAccepted)["snapshot"].(map[string]any)

	managed := w.asAdmin(http.MethodGet, "/volumes/"+id, "", http.StatusOK)["volume"].(map[string]any)
	assert.Equal(t, "error", managed["status"])
	assert.EqualValues(t, 0, managed["size"])
	failed := w.asAdmin(http.MethodGet, "/snapshots/"+snapshot["id"].(string), "", http.StatusOK)
	assert.Equal(t, "error", failed["snapshot"].(map[string]any)["status"])
	w.asAdmin(http.MethodDelete, "/volumes/"+id, "", http.StatusAccepted)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/manageablevolumes/requests.go#L49-L61
func TestGophercloudManagesExistingVolume(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "")
	provider := authenticate(t, instance)
	provider.SetToken(admin.ID)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	require.NotNil(t, admin.Project)
	storage.Endpoint = instance.URL + volumePath + "/" + admin.Project.ID + "/"
	storage.ResourceBase = ""
	storage.Microversion = "3.8"

	volume, err := manageablevolumes.ManageExisting(t.Context(), storage, manageablevolumes.ManageExistingOpts{
		Host: "sandstack@sandstack", Ref: map[string]string{"source-name": "lv"}, Name: "adopted",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, "creating", volume.Status)
	assert.Equal(t, "adopted", volume.Name)
}
