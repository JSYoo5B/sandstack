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
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L122-L181
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L4025-L4075
func TestSnapshotAscendingTupleOrderWirePreservesListViewsAndLinks(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(name string) string {
		t.Helper()
		created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{
			VolumeID: fixtureVolumeID, Name: name, Metadata: map[string]string{"origin": "snapshot order"},
		}).Extract()
		require.NoError(t, err)
		return created.ID
	}
	a := create("restorepoint")
	anchor := create("excluded marker")
	b, c := create("restorepoint"), create("restorepoint")
	projectID := volumeProjectID(t, provider)
	collection := volumePath + "/" + projectID + "/snapshots"
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, detailed := range []bool{false, true} {
		path := collection
		if detailed {
			path += "/detail"
		}
		type pageBody struct {
			Snapshots []map[string]json.RawMessage `json:"snapshots"`
			Links     []gophercloud.Link           `json:"snapshots_links"`
		}
		read := func(query url.Values) pageBody {
			t.Helper()
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			var page pageBody
			require.NoError(t, json.Unmarshal(body, &page))
			require.NotNil(t, page.Snapshots)
			for _, fields := range page.Snapshots {
				assert.JSONEq(t, `"`+fixtureVolumeID+`"`, string(fields["volume_id"]))
				assert.JSONEq(t, `"creating"`, string(fields["status"]))
				assert.JSONEq(t, `{"origin":"snapshot order"}`, string(fields["metadata"]))
				if detailed {
					assert.Len(t, fields, 11)
					assert.JSONEq(t, `"`+projectID+`"`, string(fields["os-extended-snapshot-attributes:project_id"]))
					assert.JSONEq(t, `"0%"`, string(fields["os-extended-snapshot-attributes:progress"]))
				} else {
					assert.Len(t, fields, 9)
					assert.NotContains(t, fields, "os-extended-snapshot-attributes:project_id")
					assert.NotContains(t, fields, "os-extended-snapshot-attributes:progress")
				}
			}
			return page
		}
		ids := func(page pageBody) []string {
			result := make([]string, 0, len(page.Snapshots))
			for _, fields := range page.Snapshots {
				var id string
				require.NoError(t, json.Unmarshal(fields["id"], &id))
				result = append(result, id)
			}
			return result
		}
		base := url.Values{"name": {"restorepoint"}, "status": {"creating"}, "limit": {"1"}, "sort": {"created_at:asc"}}
		query := maps.Clone(base)
		all := []string{}
		for attempt := 0; ; attempt++ {
			require.Less(t, attempt, 5, "pagination must terminate")
			page := read(query)
			all = append(all, ids(page)...)
			if len(page.Links) == 0 {
				break
			}
			require.Len(t, page.Links, 1)
			next, err := url.Parse(page.Links[0].Href)
			require.NoError(t, err)
			assert.Equal(t, path, next.Path)
			assert.Equal(t, []string{"created_at:asc"}, next.Query()["sort"])
			assert.Equal(t, base["name"], next.Query()["name"])
			require.Len(t, page.Snapshots, 1)
			assert.Equal(t, ids(page)[0], next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, []string{a, b, c}, all)
		query = maps.Clone(base)
		query.Del("limit")
		query.Set("marker", anchor)
		assert.Equal(t, []string{b, c}, ids(read(query)), "filtered-out marker still anchors the tuple")
		query.Del("marker")
		query.Set("sort", "created_at:desc")
		assert.Equal(t, []string{c, b, a}, ids(read(query)))
		query.Set("sort", "id:asc")
		byID := []string{a, b, c}
		slices.Sort(byID)
		assert.Equal(t, byID, ids(read(query)))
		query.Set("sort", "created_at:asc")
		query.Set("marker", missingVolumeMarker)
		query.Set("limit", "0")
		status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusNotFound, status, "%s", body)
		query.Set("marker", a)
		assert.Empty(t, read(query).Snapshots)
		for _, unsupported := range []string{"name:asc", "created_at:asc,id:asc", "created_at:sideways"} {
			status, _, body := request(t, instance, http.MethodGet,
				path+"?"+url.Values{"sort": {unsupported}}.Encode(), "", auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		}
	}
}
