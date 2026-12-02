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

func TestCinderMetadataStringDictionaryFilterWire(t *testing.T) {
	f := createBootableFilterFixtures(t)
	auth := map[string]string{"X-Auth-Token": f.primaryToken}
	collection := volumePath + "/" + f.primaryID + "/volumes"
	path := collection + "/detail"
	fields := map[string]string{
		"role": "boot", "env": "test", "empty": "", "quote": "can't", "line": "a\nb",
		"slash": "one\\two", "unicode": "서울",
	}
	for _, item := range []struct {
		id     string
		fields map[string]string
	}{
		{f.a.ID, fields}, {f.b.ID, map[string]string{"role": "boot", "env": "test", "empty": ""}},
		{f.off.ID, map[string]string{"role": "data", "env": "test"}},
	} {
		payload, err := json.Marshal(map[string]any{"metadata": item.fields})
		require.NoError(t, err)
		status, _, body := request(t, f.instance, http.MethodPut, collection+"/"+item.id+"/metadata", string(payload), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	base := func(values ...string) url.Values {
		return url.Values{"name": {"boot choice"}, "status": {"available"}, "sort": {"id:asc"}, "metadata": values}
	}
	type link struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	}
	read := func(t *testing.T, target string) ([]string, []link) {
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
		ids := make([]string, 0, len(page.Volumes))
		for _, volume := range page.Volumes {
			ids = append(ids, volume.ID)
		}
		return ids, page.Links
	}
	for _, test := range []struct {
		raw string
		ids []string
	}{
		{`{'role':'boot','env':'test'}`, []string{f.a.ID, f.b.ID}},
		{`{"role":"boot","env":"test"}`, []string{f.a.ID, f.b.ID}},
		{` { 'role' : 'boot', } `, []string{f.a.ID, f.b.ID}},
		{`{}`, []string{f.a.ID, f.b.ID, f.off.ID}},
		{`{'missing':''}`, []string{}}, {`{'empty':''}`, []string{f.a.ID, f.b.ID}},
		{`{'role':'ignored','role':'boot'}`, []string{f.a.ID, f.b.ID}},
		{`{'quote':"can't"}`, []string{f.a.ID}}, {`{'line':'a\nb'}`, []string{f.a.ID}},
		{`{'slash':'one\\two'}`, []string{f.a.ID}}, {`{'unicode':'서울'}`, []string{f.a.ID}},
		{"nope", []string{}}, {"[]", []string{}}, {"'text'", []string{}}, {"None", []string{}},
		{`{'role':`, []string{}}, {`{'role':'boot'} trailing`, []string{}},
	} {
		t.Run(test.raw, func(t *testing.T) {
			ids, _ := read(t, path+"?"+base(test.raw).Encode())
			assert.ElementsMatch(t, test.ids, ids)
		})
	}
	ids, _ := read(t, path+"?"+base(`{'role':'boot'}`, `[]`).Encode())
	assert.Empty(t, ids, "last invalid dictionary selects no volumes")
	query := base(`[]`, `{'role':'boot'}`)
	query.Set("limit", "1")
	next := path + "?" + query.Encode()
	all := []string{}
	for page := 0; ; page++ {
		require.Less(t, page, 4, "pagination must terminate")
		ids, links := read(t, next)
		all = append(all, ids...)
		if len(ids) == 0 {
			assert.Empty(t, links)
			break
		}
		require.Len(t, links, 1)
		assert.Equal(t, "next", links[0].Rel)
		u, err := url.Parse(links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL, u.Scheme+"://"+u.Host)
		assert.Equal(t, path, u.Path)
		assert.Equal(t, query["metadata"], u.Query()["metadata"])
		assert.Equal(t, ids[len(ids)-1], u.Query().Get("marker"))
		next = u.RequestURI()
	}
	expected := []string{f.a.ID, f.b.ID}
	slices.SortFunc(expected, strings.Compare)
	assert.Equal(t, expected, all)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/projects/"+f.primaryID+"/unavailable-list", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		target string
		status int
	}{
		{path + "?metadata=%zz", http.StatusBadRequest},
		{path + "?metadata=%7B%7D&unknown_filter=x", http.StatusBadRequest},
		{path + "?metadata=%7B%7D&marker=" + missingVolumeMarker, http.StatusNotFound},
		{path + "?metadata=%7B%7D&marker=" + f.foreign.ID, http.StatusNotFound},
		{volumePath + "/" + f.primaryID + "/snapshots/detail?metadata=%7B%7D", http.StatusBadRequest},
		{volumePath + "/" + f.primaryID + "/backups/detail?metadata=%7B%7D", http.StatusBadRequest},
	} {
		status, _, body := request(t, f.instance, http.MethodGet, test.target, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	invalid := path + "?" + base(`not a dictionary`).Encode()
	status, headers, body := request(t, f.instance, http.MethodGet, invalid, "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}`, string(body))
	ids, _ = read(t, invalid)
	assert.Empty(t, ids, "an invalid literal is a valid empty-result list request")
	ids, _ = read(t, path+"?"+base(`{'role':'boot'}`).Encode())
	assert.ElementsMatch(t, []string{f.a.ID, f.b.ID}, ids)
}
