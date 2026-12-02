package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCinderVolumeOffsetWireAndValidation(t *testing.T) {
	f := createBootableFilterFixtures(t)
	baseline := []volumes.Volume{f.a, f.b, f.off}
	slices.SortFunc(baseline, func(a, b volumes.Volume) int { return strings.Compare(a.ID, b.ID) })
	path := volumePath + "/" + f.primaryID + "/volumes/detail"
	auth := map[string]string{"X-Auth-Token": f.primaryToken}
	queryFor := func(offset string) url.Values {
		return url.Values{
			"name": {"boot choice"}, "status": {"available"}, "sort": {"id:asc"},
			"limit": {"1"}, "offset": {offset},
		}
	}
	read := func(t *testing.T, query url.Values, want []volumes.Volume) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Volumes []volumes.Volume `json:"volumes"`
			Links   []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"volumes_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Volumes)
		assert.Equal(t, want, page.Volumes)
		if len(want) == 0 {
			assert.Empty(t, page.Links)
			return
		}
		require.Len(t, page.Links, 1)
		assert.Equal(t, "next", page.Links[0].Rel)
		next, err := url.Parse(page.Links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL, next.Scheme+"://"+next.Host)
		assert.Equal(t, path, next.Path)
		for key, values := range query {
			if key != "marker" {
				assert.Equal(t, values, next.Query()[key], key)
			}
		}
		assert.Equal(t, want[len(want)-1].ID, next.Query().Get("marker"))
	}
	for _, test := range []struct {
		value string
		skip  int
	}{
		{"0", 0}, {"-0", 0}, {"1", 1}, {"+1", 1}, {"00_1", 1},
		{" 1\t", 1}, {"١", 1}, {"１", 1}, {"2", 2}, {"3", 3}, {"2147483647", 3},
	} {
		t.Run(test.value, func(t *testing.T) {
			want := baseline[test.skip:]
			if len(want) > 1 {
				want = want[:1]
			}
			read(t, queryFor(test.value), want)
		})
	}
	query := queryFor("1")
	query.Set("marker", baseline[0].ID)
	read(t, query, baseline[2:])

	control := "/_sandstack/volume/projects/" + f.primaryID + "/unavailable-list"
	status, _, body := request(t, f.instance, http.MethodPut, control, "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct{ value, message string }{
		{"", "offset must be an integer"}, {"nope", "offset must be an integer"},
		{"1.0", "offset must be an integer"}, {"0x1", "offset must be an integer"},
		{"1__0", "offset must be an integer"}, {"\x1c1", "offset must be an integer"},
		{"-1", "offset must be >= 0"}, {"-999999999999999999999999", "offset must be >= 0"},
		{"2147483648", "offset must be <= 2147483647"},
		{"999999999999999999999999", "offset must be <= 2147483647"},
	} {
		status, headers, body := request(t, f.instance, http.MethodGet, path+"?"+queryFor(test.value).Encode(), "", auth)
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":"`+test.message+`"}}`, string(body))
	}
	for _, test := range []struct {
		target string
		status int
	}{
		{path + "?offset=1&offset=2", http.StatusBadRequest},
		{path + "?offset=1&unknown_filter=x", http.StatusBadRequest},
		{path + "?offset=2147483647&marker=" + missingVolumeMarker, http.StatusNotFound},
		{path + "?offset=1&marker=" + f.foreign.ID, http.StatusNotFound},
		{volumePath + "/" + f.primaryID + "/snapshots/detail?offset=1", http.StatusBadRequest},
		{volumePath + "/" + f.primaryID + "/backups/detail?offset=1", http.StatusBadRequest},
	} {
		status, _, body := request(t, f.instance, http.MethodGet, test.target, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	query = queryFor("2147483647")
	query.Set("limit", "0")
	status, headers, body := request(t, f.instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}`, string(body))
	read(t, query, []volumes.Volume{})
	read(t, queryFor("0"), baseline[:1])
}
