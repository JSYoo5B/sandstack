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

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L505-L568
func TestGlanceStatusOperandsFollowLifecycleAndCanonicalPageQueries(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "status wire"}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type imagePage struct {
		Images []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"images"`
		First string `json:"first"`
		Next  string `json:"next"`
	}
	read := func(path string) imagePage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page imagePage
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		return page
	}
	states := func(page imagePage) map[string]string {
		result := make(map[string]string)
		for _, item := range page.Images {
			result[item.ID] = item.Status
		}
		return result
	}
	for _, test := range []struct {
		raw  []string
		want map[string]string
	}{
		{[]string{`in:"queued",active`}, map[string]string{fixtureImageID: "active", created.ID: "queued"}},
		{[]string{"eq:active"}, map[string]string{fixtureImageID: "active"}},
		{[]string{"active", "queued"}, map[string]string{created.ID: "queued"}},
		{[]string{`in:"unfinished`, "active"}, map[string]string{fixtureImageID: "active"}},
		{[]string{"in:missing, active"}, map[string]string{}},
		{[]string{"in:ACTIVE,Queued"}, map[string]string{}},
		{[]string{""}, map[string]string{}},
		{[]string{"eq:"}, map[string]string{}},
		{[]string{`in:""`}, map[string]string{}},
		{[]string{"in:"}, map[string]string{}},
	} {
		query := url.Values{"status": test.raw}
		page := read(imagesPath + "?" + query.Encode())
		assert.Equal(t, test.want, states(page), "%v", test.raw)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, []string{test.raw[len(test.raw)-1]}, first.Query()["status"])
	}

	operand := `in:"queued",active`
	query := url.Values{"status": {"neq:ignored", operand}, "limit": {"1"}}
	path := imagesPath + "?" + query.Encode()
	all := make(map[string]string)
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(path)
		for id, status := range states(page) {
			_, duplicate := all[id]
			assert.False(t, duplicate)
			all[id] = status
		}
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, []string{operand}, first.Query()["status"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", next.Path)
		assert.Equal(t, []string{operand}, next.Query()["status"])
		assert.Equal(t, "1", next.Query().Get("limit"))
		require.Len(t, page.Images, 1)
		assert.Equal(t, page.Images[0].ID, next.Query().Get("marker"))
		path = "/image" + next.RequestURI()
	}
	assert.Equal(t, map[string]string{fixtureImageID: "active", created.ID: "queued"}, all)
	query = url.Values{"status": {"active", "neq:queued"}}
	status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "Unable to filter by unknown operator 'neq'.", glanceErrorMessage(t, body))

	control := "/_sandstack/image/images/" + fixtureImageID + "/deactivated"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	query = url.Values{"status": {"in:queued,deactivated"}}
	assert.Equal(t, map[string]string{fixtureImageID: "deactivated", created.ID: "queued"},
		states(read(imagesPath+"?"+query.Encode())))
	status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, images.Delete(t.Context(), client, created.ID).ExtractErr())
	query.Set("status", "in:active,queued,deleted,pending_delete")
	assert.Equal(t, map[string]string{fixtureImageID: "active"}, states(read(imagesPath+"?"+query.Encode())))
}
