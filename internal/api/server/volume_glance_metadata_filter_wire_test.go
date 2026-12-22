package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L44-L53
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3139-L3143
func TestVolumeGlanceMetadataFilterWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project + "/volumes"
	f.send(t, http.MethodPost, owned+"/"+fixtureVolumeID+"/action",
		`{"os-set_image_metadata":{"metadata":{"os_distro":"cirros","arch":"x86_64"}}}`,
		f.owner, http.StatusOK)
	list := func(headers map[string]string, version, value string, status int) []string {
		versioned := map[string]string{"OpenStack-API-Version": "volume " + version}
		for name, header := range headers {
			versioned[name] = header
		}
		path := volumePath + "/" + f.adminProject + "/volumes/detail?all_tenants=1"
		if headers["X-Auth-Token"] == f.owner["X-Auth-Token"] {
			path = owned + "/detail?all_tenants=1"
		}
		data := f.send(t, http.MethodGet, path+"&glance_metadata="+url.QueryEscape(value), "", versioned, status)
		var listed struct {
			Volumes []struct {
				ID string `json:"id"`
			} `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(data, &listed))
		ids := []string{}
		for _, volume := range listed.Volumes {
			ids = append(ids, volume.ID)
		}
		return ids
	}

	matched := list(f.admin, "3.4", `{'os_distro':'cirros'}`, http.StatusOK)
	current := list(f.admin, "3.31", `{'os_distro':'cirros','arch':'x86_64'}`, http.StatusOK)
	partial := list(f.admin, "3.31", `{'os_distro':'cirros','arch':'arm64'}`, http.StatusOK)
	notDictionary := list(f.admin, "3.31", "cirros", http.StatusOK)
	before := list(f.admin, "3.3", `{'os_distro':'other'}`, http.StatusOK)
	member := list(f.owner, "3.30", `{'os_distro':'other'}`, http.StatusOK)
	refused := f.send(t, http.MethodGet, owned+"?glance_metadata=%7B%7D", "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.31"},
		http.StatusBadRequest)

	assert.Equal(t, []string{fixtureVolumeID}, matched)
	assert.Equal(t, []string{fixtureVolumeID}, current)
	assert.Empty(t, partial)
	assert.Empty(t, notDictionary)
	assert.Contains(t, before, fixtureVolumeID)
	assert.Contains(t, member, fixtureVolumeID)
	assert.JSONEq(t, cinderBadRequest("Invalid filters glance_metadata are found in query options."),
		string(refused))
}
