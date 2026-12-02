package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cinder e0d047d05006cf2b9e14dc6ce782a58f3bd553f1 volume/api.py#L2345-L2414
// applies the permissive pre-3.2 boolean conversion to the last filter value.
func TestGophercloudFiltersLiveBootableVolumeChoices(t *testing.T) {
	f := createBootableFilterFixtures(t)
	up, down := true, false
	list := func(t *testing.T, client *gophercloud.ServiceClient, bootable *bool, want []volumes.Volume) {
		t.Helper()
		pages, err := volumes.List(client, volumes.ListOpts{
			Bootable: bootable, Name: "boot choice", Status: "available", Limit: 1, Sort: "id:asc",
		}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	t.Run("bootable", func(t *testing.T) { list(t, f.client, &up, []volumes.Volume{f.a, f.b}) })
	t.Run("nonbootable false pointer", func(t *testing.T) { list(t, f.client, &down, []volumes.Volume{f.off}) })
	t.Run("omitted filter", func(t *testing.T) { list(t, f.client, nil, []volumes.Volume{f.a, f.b, f.off}) })
	t.Run("secondary project", func(t *testing.T) { list(t, f.secondary, &up, []volumes.Volume{f.foreign}) })
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+f.a.ID+"/unavailable-detail", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, volumes.SetBootable(t.Context(), f.client, f.a.ID, volumes.BootableOpts{Bootable: false}).ExtractErr())
	// Detailed listing reads the live flag without consuming the metadata outage.
	pages, err := volumes.List(f.client, volumes.ListOpts{Name: "boot choice", Status: "available"}).AllPages(t.Context())
	require.NoError(t, err)
	changed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	var disabled volumes.Volume
	for _, volume := range changed {
		if volume.ID == f.a.ID {
			disabled = volume
		}
	}
	require.Equal(t, f.a.ID, disabled.ID)
	want := f.a
	want.Bootable, want.UpdatedAt = "false", disabled.UpdatedAt
	assert.Equal(t, want, disabled)
	t.Run("updated bootable", func(t *testing.T) { list(t, f.client, &up, []volumes.Volume{f.b}) })
	t.Run("updated nonbootable", func(t *testing.T) { list(t, f.client, &down, []volumes.Volume{disabled, f.off}) })
	_, err = volumes.Get(t.Context(), f.client, f.a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := volumes.Get(t.Context(), f.client, f.a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &disabled, recovered)
	require.NoError(t, volumes.SetBootable(t.Context(), f.client, f.a.ID, volumes.BootableOpts{Bootable: true}).ExtractErr())
	restored, err := volumes.Get(t.Context(), f.client, f.a.ID).Extract()
	require.NoError(t, err)
	want = f.a
	want.UpdatedAt = restored.UpdatedAt
	assert.Equal(t, &want, restored)
	t.Run("restored bootable", func(t *testing.T) { list(t, f.client, &up, []volumes.Volume{*restored, f.b}) })
	t.Run("restored false baseline", func(t *testing.T) { list(t, f.client, &down, []volumes.Volume{f.off}) })
	for _, volume := range []volumes.Volume{f.b, f.off, f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, volume.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &volume, current)
	}
}

func TestVolumeBootableQueriesRetainCinder30ConversionAndPaging(t *testing.T) {
	f := createBootableFilterFixtures(t)
	path := volumePath + "/" + f.primaryID + "/volumes/detail"
	auth := map[string]string{"X-Auth-Token": f.primaryToken}
	base := func(values ...string) url.Values {
		return url.Values{
			"bootable": values, "name": {"boot choice"},
			"status": {"available"}, "sort": {"id:asc"},
		}
	}
	read := func(t *testing.T, path string) ([]volumes.Volume, []volumeLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Volumes []volumes.Volume `json:"volumes"`
			Links   []volumeLink     `json:"volumes_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Volumes)
		return page.Volumes, page.Links
	}
	for _, test := range []struct {
		name   string
		values []string
		want   []volumes.Volume
	}{
		{"false lower", []string{"false"}, []volumes.Volume{f.off}},
		{"false title", []string{"False"}, []volumes.Volume{f.off}},
		{"false upper", []string{"FALSE"}, []volumes.Volume{f.off}},
		{"empty is false", []string{""}, []volumes.Volume{f.off}},
		{"true lower", []string{"true"}, []volumes.Volume{f.a, f.b}},
		{"true title", []string{"True"}, []volumes.Volume{f.a, f.b}},
		{"true upper", []string{"TRUE"}, []volumes.Volume{f.a, f.b}},
		{"zero is true", []string{"0"}, []volumes.Volume{f.a, f.b}},
		{"off is true", []string{"off"}, []volumes.Volume{f.a, f.b}},
		{"mixed false is true", []string{"FaLsE"}, []volumes.Volume{f.a, f.b}},
		{"untrimmed false is true", []string{" false "}, []volumes.Volume{f.a, f.b}},
		{"arbitrary text is true", []string{"garbage"}, []volumes.Volume{f.a, f.b}},
		{"last true", []string{"false", "true"}, []volumes.Volume{f.a, f.b}},
		{"last false", []string{"true", "false"}, []volumes.Volume{f.off}},
		{"last empty", []string{"garbage", ""}, []volumes.Volume{f.off}},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, path+"?"+base(test.values...).Encode())
			assert.ElementsMatch(t, test.want, listed)
		})
	}

	// Cinder common.py#L258-L270 retains every original query pair in next links.
	query := base("False", "garbage", "0")
	query.Set("limit", "1")
	next := path + "?" + query.Encode()
	var all []volumes.Volume
	for pageNumber := 0; ; pageNumber++ {
		require.Less(t, pageNumber, 4, "pagination must terminate")
		listed, links := read(t, next)
		all = append(all, listed...)
		if len(listed) == 0 {
			assert.Empty(t, links)
			break
		}
		require.Len(t, links, 1)
		assert.Equal(t, "next", links[0].Rel)
		link, err := url.Parse(links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL, link.Scheme+"://"+link.Host)
		assert.Equal(t, path, link.Path)
		for key, values := range query {
			assert.Equal(t, values, link.Query()[key], key)
		}
		assert.Equal(t, listed[0].ID, link.Query().Get("marker"))
		next = link.RequestURI()
	}
	assert.ElementsMatch(t, []volumes.Volume{f.a, f.b}, all)

	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/projects/"+f.primaryID+"/unavailable-list", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		path    string
		version string
		want    int
	}{
		{path + "?bootable=true&marker=" + missingVolumeMarker, "", http.StatusNotFound},
		{path + "?bootable=true&marker=" + f.foreign.ID, "", http.StatusNotFound},
		{path + "?bootable=true&unknown_filter=x", "", http.StatusBadRequest},
		{path + "?bootable=true", "volume 3.2", http.StatusNotAcceptable},
		{volumePath + "/" + f.primaryID + "/snapshots/detail?bootable=true", "", http.StatusBadRequest},
		{volumePath + "/" + f.primaryID + "/backups/detail?bootable=true", "", http.StatusBadRequest},
	} {
		headers := map[string]string{"X-Auth-Token": f.primaryToken}
		if test.version != "" {
			headers["OpenStack-API-Version"] = test.version
		}
		status, _, body := request(t, f.instance, http.MethodGet, test.path, "", headers)
		require.Equal(t, test.want, status, "%s", body)
	}
	filtered := path + "?" + base("garbage").Encode()
	status, headers, body := request(t, f.instance, http.MethodGet, filtered, "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Empty(t, headers.Get("Retry-After"))
	assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}`, string(body))
	listed, _ := read(t, filtered)
	assert.ElementsMatch(t, []volumes.Volume{f.a, f.b}, listed)
	for _, expected := range []volumes.Volume{f.a, f.b, f.off, f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}

type bootableFilterFixtures struct {
	instance                                *httptest.Server
	client, secondary                       *gophercloud.ServiceClient
	primaryToken, secondaryToken, primaryID string
	admin                                   map[string]string
	a, b, off, other, pending, foreign      volumes.Volume
}

func createBootableFilterFixtures(t *testing.T) bootableFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	secondary, err := openstack.NewBlockStorageV3(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	create := func(client *gophercloud.ServiceClient, name, imageID string, complete, bootable bool) volumes.Volume {
		t.Helper()
		volume, err := volumes.Create(t.Context(), client, volumes.CreateOpts{Name: name, Size: 1, ImageID: imageID}, nil).Extract()
		require.NoError(t, err)
		if complete {
			status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(volume.ID), "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
		}
		if bootable && imageID == "" {
			require.NoError(t, volumes.SetBootable(t.Context(), client, volume.ID, volumes.BootableOpts{Bootable: true}).ExtractErr())
		}
		current, err := volumes.Get(t.Context(), client, volume.ID).Extract()
		require.NoError(t, err)
		if bootable {
			assert.Equal(t, "true", current.Bootable)
		} else {
			assert.Equal(t, "false", current.Bootable)
		}
		return *current
	}
	return bootableFilterFixtures{
		instance: instance, client: client, secondary: secondary, admin: admin,
		primaryToken: provider.Token(), secondaryToken: second.Token(), primaryID: volumeProjectID(t, provider),
		a:       create(client, "boot choice", "", true, true),
		b:       create(client, "boot choice", fixtureImageID, true, true),
		off:     create(client, "boot choice", "", true, false),
		other:   create(client, "different name", "", true, true),
		pending: create(client, "boot choice", "", false, true),
		foreign: create(secondary, "boot choice", "", true, true),
	}
}
