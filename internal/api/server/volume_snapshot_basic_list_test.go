package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsBasicSnapshotListForVolumeCreation(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	created, err := snapshots.Create(ctx, client, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "selected-source", Metadata: map[string]string{"origin": "basic-list"},
	}).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "complete-create"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	pages, err := snapshots.List(client, snapshots.ListOpts{
		Name: "selected-source", Status: "available", Limit: 1, Sort: "id:asc",
	}).AllPages(ctx)

	require.NoError(t, err)
	listed, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	selected := listed[0]
	assert.Equal(t, created.ID, selected.ID)
	assert.Equal(t, fixtureVolumeID, selected.VolumeID)
	assert.Equal(t, "available", selected.Status)
	assert.Equal(t, map[string]string{"origin": "basic-list"}, selected.Metadata)
	volume, err := volumes.Create(ctx, client, volumes.CreateOpts{
		SnapshotID: selected.ID, Name: "restored-from-basic-list",
	}, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, volume.SnapshotID)
	assert.Equal(t, selected.Size, volume.Size)
	status, _, body = request(t, instance, http.MethodPut, volumeCompleteCreatePath(volume.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	ready, err := volumes.Get(ctx, client, volume.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", ready.Status)
	assert.Equal(t, selected.ID, ready.SnapshotID)
	assert.Equal(t, selected.Size, ready.Size)
}

// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/views/snapshots.py#L38-L62
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/contrib/extended_snapshot_attributes.py#L22-L43
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/snapshots.py#L122-L181
func TestCinderBasicSnapshotListWireAndPagination(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots"
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	read := func(path string) []byte {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
		assert.Equal(t, "no-store", headers.Get("Cache-Control"))
		return body
	}
	assert.JSONEq(t, `{"snapshots":[]}`, string(read(collection)))
	expected := map[string]string{}
	var ids []string
	var namedID string
	for _, opts := range []snapshots.CreateOpts{
		{VolumeID: fixtureVolumeID, Metadata: map[string]string{"entry": "unnamed"}},
		{VolumeID: fixtureVolumeID, Name: "filter-me", Description: "saved", Metadata: map[string]string{"entry": "named"}},
	} {
		created, err := snapshots.Create(ctx, client, opts).Extract()
		require.NoError(t, err)
		name, description := "null", "null"
		if opts.Name != "" {
			name = fmt.Sprintf("%q", opts.Name)
			namedID = created.ID
		}
		if opts.Description != "" {
			description = fmt.Sprintf("%q", opts.Description)
		}
		metadata, err := json.Marshal(opts.Metadata)
		require.NoError(t, err)
		expected[created.ID] = fmt.Sprintf(`{
			"id":%q,"created_at":%q,"updated_at":null,"name":%s,"description":%s,
			"volume_id":%q,"status":"creating","size":1,"metadata":%s
		}`, created.ID, created.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000"),
			name, description, fixtureVolumeID, metadata)
		ids = append(ids, created.ID)
	}
	slices.Sort(ids)
	all := []string{expected[ids[0]], expected[ids[1]]}
	for _, tc := range []struct {
		query string
		rows  []string
	}{
		{query: "?sort=id:asc", rows: all},
		{query: "?name=filter-me", rows: []string{expected[namedID]}},
		{query: "?status=creating&sort=id:asc", rows: all},
		{query: "?name=filter-me&status=available"},
	} {
		assert.JSONEq(t, `{"snapshots":[`+strings.Join(tc.rows, ",")+`]}`, string(read(collection+tc.query)))
	}
	query := url.Values{"status": {"creating"}, "sort": {"id:asc"}, "limit": {"1"}}
	path := collection + "?" + query.Encode()
	for _, id := range ids {
		var page struct {
			Snapshots []json.RawMessage  `json:"snapshots"`
			Links     []gophercloud.Link `json:"snapshots_links"`
		}
		require.NoError(t, json.Unmarshal(read(path), &page))
		require.Len(t, page.Snapshots, 1)
		assert.JSONEq(t, expected[id], string(page.Snapshots[0]))
		require.Len(t, page.Links, 1)
		assert.Equal(t, "next", page.Links[0].Rel)
		next, err := url.Parse(page.Links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, instance.URL+collection, next.Scheme+"://"+next.Host+next.Path)
		query.Set("marker", id)
		assert.Equal(t, query, next.Query())
		path = next.RequestURI()
	}
	assert.JSONEq(t, `{"snapshots":[]}`, string(read(path)))
	foreignPath := volumePath + "/" + volumeProjectID(t, second) + "/snapshots"
	status, headers, body := request(t, instance, http.MethodGet, foreignPath, "",
		map[string]string{"X-Auth-Token": second.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"snapshots":[]}`, string(body))
	for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		status, responseHeaders, body := request(t, instance, http.MethodGet, collection, "", headers)
		requireNovaFault(t, http.StatusUnauthorized, "unauthorized", status, responseHeaders, body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, headers, body = request(t, instance, http.MethodGet, collection, "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, body)
	status, headers, body = request(t, instance, http.MethodGet, collection+"?limit=-1", "", auth)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
}
