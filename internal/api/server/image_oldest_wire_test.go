package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageAscendingSortWireLinksAndVisibleMarkers(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	create := func(name string) images.Image {
		t.Helper()
		image, err := images.Create(t.Context(), clients[0], images.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
		return *image
	}
	anchor := create("excluded marker")
	candidates := []images.Image{create("oldest wire"), create("oldest wire"), create("oldest wire")}
	slices.SortFunc(candidates, func(a, b images.Image) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	want := []string{candidates[0].ID, candidates[1].ID, candidates[2].ID}
	private := images.ImageVisibilityPrivate
	foreign, err := images.Create(t.Context(), clients[1], images.CreateOpts{Name: "oldest wire", Visibility: &private}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type pageBody struct {
		Images []images.Image `json:"images"`
		First  string         `json:"first"`
		Next   string         `json:"next"`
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
	query := url.Values{"name": {"oldest wire"}, "status": {"queued"}, "sort_key": {"\x1ccreated_at\x1f"}, "sort_dir": {"\t asc \u00a0"}, "limit": {"1"}}
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 5, "pagination must terminate")
		page := read(query)
		all = append(all, ids(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, imagesPath, first.Path)
		assert.Empty(t, first.Query().Get("marker"))
		assert.Equal(t, query["sort_key"], first.Query()["sort_key"])
		assert.Equal(t, query["sort_dir"], first.Query()["sort_dir"])
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", next.Path)
		assert.Equal(t, query["sort_key"], next.Query()["sort_key"])
		assert.Equal(t, query["sort_dir"], next.Query()["sort_dir"])
		require.NotEmpty(t, page.Images)
		assert.Equal(t, page.Images[len(page.Images)-1].ID, next.Query().Get("marker"))
		query = next.Query()
	}
	assert.Equal(t, want, all)
	base := url.Values{"name": {"oldest wire"}, "status": {"queued"}, "sort_key": {"created_at"}, "sort_dir": {"asc"}}
	marked := maps.Clone(base)
	marked.Set("marker", anchor.ID)
	assert.Equal(t, want, ids(read(marked)), "visible marker may be excluded by current filters")
	marked.Set("marker", candidates[0].ID)
	assert.Equal(t, want[1:], ids(read(marked)))
	onlyDirection := maps.Clone(base)
	onlyDirection.Del("sort_key")
	assert.Equal(t, want, ids(read(onlyDirection)))
	onlyKey := maps.Clone(base)
	onlyKey.Del("sort_dir")
	reverse := slices.Clone(want)
	slices.Reverse(reverse)
	assert.Equal(t, reverse, ids(read(onlyKey)))
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/image/projects/"+tokenProjectID(t, provider)+"/unavailable-list", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		query  string
		status int
	}{
		{"sort_key=size&sort_dir=asc", http.StatusBadRequest},
		{"sort_dir=ASC", http.StatusBadRequest},
		{"sort_dir=", http.StatusBadRequest},
		{"sort_key=", http.StatusBadRequest},
		{"sort_dir=asc&sort_dir=desc", http.StatusBadRequest},
		{"sort_key=created_at&sort_key=id", http.StatusBadRequest},
		{"sort=created_at:asc,name:desc", http.StatusBadRequest},
		{"sort_dir=asc&unknown_filter=x", http.StatusBadRequest},
		{"sort_dir=asc&marker=" + missingNetworkMarker, http.StatusBadRequest},
		{"sort_dir=asc&marker=" + foreign.ID, http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+test.query, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	base.Set("limit", "0")
	status, headers, body := request(t, instance, http.MethodGet, imagesPath+"?"+base.Encode(), "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Equal(t, "Image list is temporarily unavailable.\n", string(body))
	assert.Empty(t, read(base).Images)
}
