package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L672-L739
func TestImageNameSortWireTupleMarkersDefaultsAndRawPageQueries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	create := func(name string) string {
		t.Helper()
		created, err := images.Create(t.Context(), clients[0], images.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
		return created.ID
	}
	zulu, alpha, bravoOld, bravoNew := create("zulu"), create("alpha"), create("bravo"), create("bravo")
	anchor := create("delta")
	private := images.ImageVisibilityPrivate
	foreign, err := images.Create(t.Context(), clients[1], images.CreateOpts{
		Name: "bravo", Visibility: &private,
	}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type pageBody struct {
		Images []struct {
			ID string `json:"id"`
		} `json:"images"`
		First string `json:"first"`
		Next  string `json:"next"`
	}
	read := func(query url.Values) pageBody {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		return page
	}
	ids := func(page pageBody) []string {
		result := make([]string, 0, len(page.Images))
		for _, image := range page.Images {
			result = append(result, image.ID)
		}
		return result
	}
	base := url.Values{
		"name": {"in:alpha,bravo,zulu"}, "status": {"queued"},
		"sort_key": {"\x1cname\x1f"}, "sort_dir": {"\u00a0asc\t"},
	}
	want := []string{alpha, bravoOld, bravoNew, zulu}
	query := maps.Clone(base)
	query.Set("limit", "1")
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 6, "pagination must terminate")
		page := read(query)
		all = append(all, ids(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", first.Path)
		assert.Equal(t, base["sort_key"], first.Query()["sort_key"])
		assert.Equal(t, base["sort_dir"], first.Query()["sort_dir"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", next.Path)
		assert.Equal(t, base["sort_key"], next.Query()["sort_key"])
		assert.Equal(t, base["sort_dir"], next.Query()["sort_dir"])
		assert.Equal(t, base["name"], next.Query()["name"])
		require.Len(t, page.Images, 1)
		assert.Equal(t, page.Images[0].ID, next.Query().Get("marker"))
		query = next.Query()
	}
	assert.Equal(t, want, all)
	query = maps.Clone(base)
	query.Set("marker", anchor)
	assert.Equal(t, []string{zulu}, ids(read(query)), "visible excluded-filter marker still anchors name order")
	query.Set("sort_dir", "desc")
	assert.Equal(t, []string{bravoNew, bravoOld, alpha}, ids(read(query)))
	query = maps.Clone(base)
	query.Del("sort_dir")
	descending := slices.Clone(want)
	slices.Reverse(descending)
	assert.Equal(t, descending, ids(read(query)), "name without direction defaults descending")
	query = maps.Clone(base)
	query.Del("sort_key")
	assert.Equal(t, []string{zulu, alpha, bravoOld, bravoNew}, ids(read(query)), "direction alone keeps creation-time key")

	for _, test := range []struct {
		marker string
		status int
	}{
		{missingNetworkMarker, http.StatusBadRequest},
		{foreign.ID, http.StatusForbidden},
	} {
		query = maps.Clone(base)
		query.Set("marker", test.marker)
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		assert.Equal(t, test.status, status, "%s", body)
	}
}
