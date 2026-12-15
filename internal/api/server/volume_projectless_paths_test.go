package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type projectlessLinks struct {
	Volume struct {
		Links []struct {
			Href string `json:"href"`
			Rel  string `json:"rel"`
		} `json:"links"`
	} `json:"volume"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L57-L97
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L242-L300
func TestVolumeRoutesWithoutProjectIDWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	projectID := volumeProjectID(t, provider)
	auth := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	show := func(t *testing.T, path, version string) projectlessLinks {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth(version))
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Equal(t, "volume "+version, headers.Get("OpenStack-API-Version"))
		var shown projectlessLinks
		require.NoError(t, json.Unmarshal(body, &shown))
		require.Len(t, shown.Volume.Links, 2)
		return shown
	}

	for _, version := range []string{"3.0", "3.66", "3.67"} {
		t.Run("links at "+version, func(t *testing.T) {
			withProject := show(t, volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID, version)
			withoutProject := show(t, volumePath+"/volumes/"+fixtureVolumeID, version)

			assert.Equal(t, instance.URL+volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID,
				withProject.Volume.Links[0].Href)
			assert.Equal(t, instance.URL+"/volume/"+projectID+"/volumes/"+fixtureVolumeID,
				withProject.Volume.Links[1].Href)
			assert.Equal(t, instance.URL+volumePath+"/volumes/"+fixtureVolumeID, withoutProject.Volume.Links[0].Href)
			assert.Equal(t, instance.URL+"/volume/volumes/"+fixtureVolumeID, withoutProject.Volume.Links[1].Href)
		})
	}

	status, _, body := request(t, instance, http.MethodPost, volumePath+"/volumes",
		`{"volume":{"size":1}}`, auth("3.67"))
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, volumePath+"/volumes?limit=1", "", auth("3.67"))
	require.Equal(t, http.StatusOK, status, "%s", body)
	var page struct {
		Volumes []map[string]any `json:"volumes"`
		Links   []struct {
			Href string `json:"href"`
		} `json:"volumes_links"`
	}
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Volumes, 1)
	require.Len(t, page.Links, 1)
	assert.True(t, strings.HasPrefix(page.Links[0].Href, instance.URL+volumePath+"/volumes?"), page.Links[0].Href)

	for _, test := range []struct {
		name, method, path, token string
		status                    int
		message                   string
	}{
		{"detail list", http.MethodGet, volumePath + "/volumes/detail", provider.Token(), 200, ""},
		{"snapshot list", http.MethodGet, volumePath + "/snapshots", provider.Token(), 200, ""},
		{"volume metadata", http.MethodGet, volumePath + "/volumes/" + fixtureVolumeID + "/metadata", provider.Token(), 200, ""},
		{"volume types", http.MethodGet, volumePath + "/types", provider.Token(), 200, ""},
		{"limits", http.MethodGet, volumePath + "/limits", provider.Token(), 200, ""},
		{"missing volume", http.MethodGet, volumePath + "/volumes/00000000-0000-0000-0000-000000000000", provider.Token(), 404,
			"Volume 00000000-0000-0000-0000-000000000000 could not be found."},
		{"missing token", http.MethodGet, volumePath + "/volumes", "", 401, ""},
		{"unscoped token", http.MethodGet, volumePath + "/volumes", unscoped.Token(), 403, "A project-scoped token is required."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, "", map[string]string{
				"X-Auth-Token": test.token, "OpenStack-API-Version": "volume 3.67",
			})

			assert.Equal(t, test.status, status, "%s", body)
			if test.message != "" {
				assert.Contains(t, string(body), test.message)
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L57-L97
func TestGophercloudUsesBlockStorageEndpointWithoutProjectID(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.67")
	client.Endpoint = instance.URL + volumePath + "/"

	created, err := volumes.Create(t.Context(), client, volumes.CreateOpts{Size: 1, Name: "projectless"}, nil).Extract()
	require.NoError(t, err)
	read, err := volumes.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := volumes.List(client, nil).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	assert.Equal(t, "projectless", read.Name)
	assert.Equal(t, volumeProjectID(t, provider), read.TenantID)
	assert.Len(t, listed, 2)
}
