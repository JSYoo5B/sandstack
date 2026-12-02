package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L174-L177
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestCinderNameSortWireMarkersOffsetAndResourceBoundary(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	foreignClient, err := openstack.NewBlockStorageV3(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(client *gophercloud.ServiceClient, name, pool string) string {
		t.Helper()
		created, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
			Name: name, Size: 1, Metadata: map[string]string{"pool": pool},
		}, nil).Extract()
		require.NoError(t, err)
		return created.ID
	}
	zulu, alphaFirst := create(client, "zulu", "name wire"), create(client, "alpha", "name wire")
	bravo, alphaLater := create(client, "bravo", "name wire"), create(client, "alpha", "name wire")
	anchor := create(client, "delta", "excluded")
	foreign := create(foreignClient, "alpha", "name wire")
	path := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/detail"
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type pageBody struct {
		Volumes []struct {
			ID string `json:"id"`
		} `json:"volumes"`
		Links []gophercloud.Link `json:"volumes_links"`
	}
	read := func(query url.Values) pageBody {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Volumes)
		return page
	}
	ids := func(page pageBody) []string {
		result := make([]string, 0, len(page.Volumes))
		for _, volume := range page.Volumes {
			result = append(result, volume.ID)
		}
		return result
	}
	base := url.Values{"metadata": {"{'pool': 'name wire'}"}, "status": {"creating"}, "limit": {"1"}}
	for _, test := range []struct {
		sort   string
		offset string
		want   []string
	}{
		{"name:asc", "0", []string{alphaFirst, alphaLater, bravo, zulu}},
		{"name:desc", "0", []string{zulu, bravo, alphaLater, alphaFirst}},
		{"name:asc", "1", []string{alphaLater, zulu}},
	} {
		query := maps.Clone(base)
		query.Set("sort", test.sort)
		query.Set("offset", test.offset)
		all := []string{}
		for attempt := 0; ; attempt++ {
			require.Less(t, attempt, 6, "pagination must terminate")
			page := read(query)
			all = append(all, ids(page)...)
			if len(page.Links) == 0 {
				break
			}
			require.Len(t, page.Links, 1)
			next, err := url.Parse(page.Links[0].Href)
			require.NoError(t, err)
			assert.Equal(t, test.sort, next.Query().Get("sort"))
			assert.Equal(t, test.offset, next.Query().Get("offset"))
			assert.Equal(t, base["metadata"], next.Query()["metadata"])
			require.Len(t, page.Volumes, 1)
			assert.Equal(t, page.Volumes[0].ID, next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, test.want, all)
	}
	query := maps.Clone(base)
	query.Del("limit")
	query.Set("sort", "name:asc")
	query.Set("marker", anchor)
	assert.Equal(t, []string{zulu}, ids(read(query)))
	query.Set("sort", "name:desc")
	assert.Equal(t, []string{bravo, alphaLater, alphaFirst}, ids(read(query)))
	query.Del("marker")
	query.Del("sort")
	assert.Equal(t, []string{alphaLater, bravo, alphaFirst, zulu}, ids(read(query)), "omitted sort keeps newest-first default")
	query.Set("sort", "name:asc")
	query.Set("marker", foreign)
	status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	for _, resource := range []string{"snapshots", "backups"} {
		status, _, body := request(t, instance, http.MethodGet,
			volumePath+"/"+volumeProjectID(t, provider)+"/"+resource+"/detail?sort=name:asc", "", auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
}
