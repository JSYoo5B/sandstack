package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1603-L1658
func TestImageSortExpressionsWireLinksConflictsAndListFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	create := func(name string) string {
		t.Helper()
		created, err := images.Create(t.Context(), client, images.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
		return created.ID
	}
	zulu, alpha, bravo := create("zulu"), create("alpha"), create("bravo")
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
	base := func(expression string) url.Values {
		return url.Values{"name": {"in:alpha,bravo,zulu"}, "status": {"queued"}, "sort": {expression}}
	}
	for _, test := range []struct {
		expression string
		want       []string
	}{
		{"name:asc", []string{alpha, bravo, zulu}},
		{"name:desc", []string{zulu, bravo, alpha}},
		{"name", []string{zulu, bravo, alpha}},
		{"name:", []string{zulu, bravo, alpha}},
		{" name : \x1f\t", []string{zulu, bravo, alpha}},
		{"created_at:asc", []string{zulu, alpha, bravo}},
		{"created_at:desc", []string{bravo, alpha, zulu}},
	} {
		assert.Equal(t, test.want, ids(read(base(test.expression))), test.expression)
	}
	expression := "\x1c name : asc \x1f"
	query := base(expression)
	query.Set("limit", "1")
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 5, "pagination must terminate")
		page := read(query)
		all = append(all, ids(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, []string{expression}, first.Query()["sort"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", next.Path)
		assert.Equal(t, []string{expression}, next.Query()["sort"])
		assert.Equal(t, base(expression)["name"], next.Query()["name"])
		require.Len(t, page.Images, 1)
		assert.Equal(t, page.Images[0].ID, next.Query().Get("marker"))
		query = next.Query()
	}
	assert.Equal(t, []string{alpha, bravo, zulu}, all)

	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/projects/"+tokenProjectID(t, provider)+"/unavailable-list", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, query := range []url.Values{
		{"sort": {"name:asc"}, "sort_key": {""}},
		{"sort": {"name:asc"}, "sort_dir": {""}},
		{"sort": {"name:asc"}, "sort_key": {"name"}, "sort_dir": {"asc"}},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Equal(t, "Old and new sorting syntax cannot be combined", glanceErrorMessage(t, body))
	}
	for _, query := range []url.Values{
		{"sort": {""}}, {"sort": {"size:asc"}}, {"sort": {"name:ASC"}},
		{"sort": {"name::asc"}}, {"sort": {"name:asc,created_at:desc"}},
		{"sort": {"name:asc", "name:asc"}}, {"sort": {"name:asc"}, "marker": {missingNetworkMarker}},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	query = base("name:asc")
	query.Set("limit", "0")
	status, headers, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Equal(t, "Image list is temporarily unavailable.", glanceErrorMessage(t, body))
	assert.Empty(t, read(query).Images)
}
