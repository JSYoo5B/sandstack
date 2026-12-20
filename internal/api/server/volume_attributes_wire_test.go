package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	hostAttribute    = "os-vol-host-attr:host"
	tenantAttribute  = "os-vol-tenant-attr:tenant_id"
	migstatAttribute = "os-vol-mig-status-attr:migstat"
	nameIDAttribute  = "os-vol-mig-status-attr:name_id"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_host_attribute.py#L20-L39
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_mig_status_attribute.py#L20-L40
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_tenant_attribute.py#L20-L39
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volumes.py#L170-L213
func TestVolumeAdminAttributesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project + "/volumes"
	administered := volumePath + "/" + f.adminProject + "/volumes"
	show := func(collection string, headers map[string]string) map[string]any {
		var decoded struct {
			Volume map[string]any `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(
			f.send(t, http.MethodGet, collection+"/"+fixtureVolumeID, "", headers, http.StatusOK), &decoded))
		return decoded.Volume
	}
	detail := func(collection string, headers map[string]string) map[string]any {
		var decoded struct {
			Volumes []map[string]any `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(
			f.send(t, http.MethodGet, collection+"/detail?all_tenants=1", "", headers, http.StatusOK), &decoded))
		for _, volume := range decoded.Volumes {
			if volume["id"] == fixtureVolumeID {
				return volume
			}
		}
		require.FailNow(t, "fixture volume not listed")
		return nil
	}

	adminViews := []map[string]any{show(administered, f.admin), detail(administered, f.admin)}
	memberViews := []map[string]any{show(owned, f.owner), detail(owned, f.owner), show(owned, f.reader)}
	updated := f.send(t, http.MethodPut, administered+"/"+fixtureVolumeID, `{"volume":{"name":"renamed"}}`,
		f.admin, http.StatusOK)
	f.send(t, http.MethodPost, administered+"/"+fixtureVolumeID+"/action",
		`{"os-migrate_volume":{"host":"sandstack@sandstack"}}`, f.admin, http.StatusAccepted)
	migrating := show(administered, f.admin)

	for _, view := range adminViews {
		assert.Equal(t, "sandstack@sandstack#sandstack", view[hostAttribute])
		assert.Equal(t, f.project, view[tenantAttribute])
		assert.Contains(t, view, migstatAttribute)
		assert.Nil(t, view[migstatAttribute])
		assert.Contains(t, view, nameIDAttribute)
		assert.Nil(t, view[nameIDAttribute])
	}
	for _, view := range memberViews {
		assert.Equal(t, f.project, view[tenantAttribute])
		assert.NotContains(t, view, hostAttribute)
		assert.NotContains(t, view, migstatAttribute)
		assert.NotContains(t, view, nameIDAttribute)
	}
	assert.NotContains(t, string(updated), hostAttribute)
	assert.NotContains(t, string(updated), tenantAttribute)
	assert.Equal(t, "starting", migrating[migstatAttribute])
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/results.go#L84-L89
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L56-L100
func TestGophercloudReadsVolumeAdminAttributes(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	require.NoError(t, volumes.ResetStatus(t.Context(), client, fixtureVolumeID, volumes.ResetStatusOpts{
		MigrationStatus: "error",
	}).ExtractErr())

	result := volumes.Get(t.Context(), client, fixtureVolumeID)
	volume, err := result.Extract()
	require.NoError(t, err)
	var migration struct {
		Volume struct {
			MigrationStatus *string `json:"os-vol-mig-status-attr:migstat"`
		} `json:"volume"`
	}
	require.NoError(t, result.ExtractIntoStructPtr(&migration, ""))

	assert.Equal(t, "sandstack@sandstack#sandstack", volume.Host)
	assert.Equal(t, f.project, volume.TenantID)
	require.NotNil(t, migration.Volume.MigrationStatus)
	assert.Equal(t, "error", *migration.Volume.MigrationStatus)
}
