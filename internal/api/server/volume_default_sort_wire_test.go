package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
func TestCinderOmittedSortUsesNewestTupleAndRetainsOmissionInLinks(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(name string) string {
		t.Helper()
		created, err := volumes.Create(t.Context(), client, volumes.CreateOpts{Name: name, Size: 1}, nil).Extract()
		require.NoError(t, err)
		return created.ID
	}
	a := create("default wire")
	anchor := create("excluded marker")
	b, c, d := create("default wire"), create("default wire"), create("default wire")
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
		assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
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
	base := url.Values{"name": {"default wire"}, "status": {"creating"}, "limit": {"1"}}
	for _, test := range []struct {
		offset string
		want   []string
	}{
		{"0", []string{d, c, b, a}},
		{"1", []string{c, a}},
	} {
		query := maps.Clone(base)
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
			assert.Equal(t, "next", page.Links[0].Rel)
			next, err := url.Parse(page.Links[0].Href)
			require.NoError(t, err)
			assert.Equal(t, path, next.Path)
			assert.NotContains(t, next.Query(), "sort")
			assert.Equal(t, test.offset, next.Query().Get("offset"))
			assert.Equal(t, base["name"], next.Query()["name"])
			require.Len(t, page.Volumes, 1)
			assert.Equal(t, page.Volumes[0].ID, next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, test.want, all)
	}
	query := maps.Clone(base)
	query.Del("limit")
	query.Set("marker", anchor)
	assert.Equal(t, []string{a}, ids(read(query)), "excluded-filter marker uses its creation tuple")
	query.Del("marker")
	query.Set("sort", "id:asc")
	byID := []string{a, b, c, d}
	slices.Sort(byID)
	assert.Equal(t, byID, ids(read(query)), "explicit ID sorting retains its independent contract")
}
