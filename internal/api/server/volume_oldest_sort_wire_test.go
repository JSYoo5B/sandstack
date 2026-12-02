package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCinderCreatedAscendingSortWireAndMarkers(t *testing.T) {
	f := createBootableFilterFixtures(t)
	baseline := []volumes.Volume{f.a, f.b, f.off}
	slices.SortFunc(baseline, func(a, b volumes.Volume) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	path := volumePath + "/" + f.primaryID + "/volumes/detail"
	auth := map[string]string{"X-Auth-Token": f.primaryToken}
	query := url.Values{"name": {"boot choice"}, "status": {"available"}, "sort": {"created_at:asc"}, "limit": {"1"}}
	type link struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	}
	read := func(target string) ([]volumes.Volume, []link) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, target, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Volumes []volumes.Volume `json:"volumes"`
			Links   []link           `json:"volumes_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Volumes)
		return page.Volumes, page.Links
	}
	next := path + "?" + query.Encode()
	all := []volumes.Volume{}
	for page := 0; ; page++ {
		require.Less(t, page, 5, "pagination must terminate")
		items, links := read(next)
		all = append(all, items...)
		if len(items) == 0 {
			assert.Empty(t, links)
			break
		}
		require.Len(t, links, 1)
		assert.Equal(t, "next", links[0].Rel)
		u, err := url.Parse(links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL, u.Scheme+"://"+u.Host)
		assert.Equal(t, path, u.Path)
		for key, values := range query {
			assert.Equal(t, values, u.Query()[key], key)
		}
		assert.Equal(t, items[len(items)-1].ID, u.Query().Get("marker"))
		next = u.RequestURI()
	}
	assert.Equal(t, baseline, all)
	// These visible markers are excluded by name or status, but still anchor
	// the tuple before filtering and offset selection.
	for _, marker := range []volumes.Volume{f.other, f.pending} {
		marked := maps.Clone(query)
		marked.Set("marker", marker.ID)
		marked.Set("offset", "1")
		items, _ := read(path + "?" + marked.Encode())
		assert.Empty(t, items)
	}
	marked := maps.Clone(query)
	marked.Set("marker", baseline[0].ID)
	marked.Set("offset", "1")
	items, _ := read(path + "?" + marked.Encode())
	assert.Equal(t, baseline[2:3], items)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/projects/"+f.primaryID+"/unavailable-list", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		target string
		status int
	}{
		{path + "?sort=created_at:sideways", http.StatusBadRequest},
		{path + "?sort=created_at:asc,id:desc", http.StatusBadRequest},
		{path + "?sort=created_at:asc&sort=id:asc", http.StatusBadRequest},
		{path + "?sort=created_at:asc&unknown_filter=x", http.StatusBadRequest},
		{path + "?sort=created_at:asc&marker=" + missingVolumeMarker, http.StatusNotFound},
		{path + "?sort=created_at:asc&marker=" + f.foreign.ID, http.StatusNotFound},
		{volumePath + "/" + f.primaryID + "/snapshots/detail?sort=name:asc", http.StatusBadRequest},
		{volumePath + "/" + f.primaryID + "/backups/detail?sort=name:asc", http.StatusBadRequest},
	} {
		status, _, body := request(t, f.instance, http.MethodGet, test.target, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	status, headers, body := request(t, f.instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}`, string(body))
	items, _ = read(path + "?" + query.Encode())
	assert.Equal(t, baseline[:1], items)
}
