package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3917-L3931
func TestSnapshotVolumeFilterUsesLastLiteralAndPreservesRawPageQueries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	foreignVolumeClient, err := openstack.NewBlockStorageV3(authenticateSecond(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := volumes.Create(t.Context(), clients.volume, volumes.CreateOpts{Size: 2}, nil).Extract()
	require.NoError(t, err)
	foreign, err := volumes.Create(t.Context(), foreignVolumeClient, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, id := range []string{other.ID, foreign.ID} {
		status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(id), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	create := func(clientID string, foreign bool) string {
		t.Helper()
		client := clients.volume
		if foreign {
			client = foreignVolumeClient
		}
		item, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{VolumeID: clientID, Name: "source choice", Metadata: map[string]string{"role": "baseline"}}).Extract()
		require.NoError(t, err)
		return item.ID
	}
	a := create(fixtureVolumeID, false)
	anchor := create(other.ID, false)
	b, c := create(fixtureVolumeID, false), create(fixtureVolumeID, false)
	hidden := create(foreign.ID, true)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots"
	for _, detailed := range []bool{false, true} {
		path := collection
		if detailed {
			path += "/detail"
		}
		type pageBody struct {
			Items []struct {
				ID       string `json:"id"`
				VolumeID string `json:"volume_id"`
			} `json:"snapshots"`
			Links []struct {
				Href string `json:"href"`
			} `json:"snapshots_links"`
		}
		read := func(query url.Values, want ...string) pageBody {
			t.Helper()
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var page pageBody
			require.NoError(t, json.Unmarshal(body, &page))
			require.NotNil(t, page.Items)
			ids := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				ids = append(ids, item.ID)
				assert.Equal(t, fixtureVolumeID, item.VolumeID)
				assert.NotEqual(t, hidden, item.ID)
			}
			assert.Equal(t, append([]string{}, want...), ids)
			return page
		}
		base := url.Values{"volume_id": {"not a UUID", fixtureVolumeID}, "name": {"source choice"}, "status": {"creating"}, "sort": {"created_at:asc"}, "limit": {"1"}}
		query, err := url.ParseQuery(base.Encode())
		require.NoError(t, err)
		expected := []string{a, b, c}
		for i := 0; i < 4; i++ {
			var want []string
			if i < len(expected) {
				want = []string{expected[i]}
			}
			page := read(query, want...)
			if i == 3 {
				assert.Empty(t, page.Links)
				break
			}
			require.Len(t, page.Links, 1)
			next, err := url.Parse(page.Links[0].Href)
			require.NoError(t, err)
			assert.Equal(t, path, next.Path)
			for key, values := range base {
				assert.Equal(t, values, next.Query()[key], key)
			}
			assert.Equal(t, expected[i], next.Query().Get("marker"))
			query = next.Query()
		}
		query, err = url.ParseQuery(base.Encode())
		require.NoError(t, err)
		query.Del("limit")
		query.Set("marker", anchor)
		read(query, b, c)
		query.Del("marker")
		for _, value := range []string{"", missingVolumeMarker, foreign.ID, "eq:" + fixtureVolumeID, "in:" + fixtureVolumeID, "https://volume.test/volumes/" + fixtureVolumeID} {
			query["volume_id"] = []string{fixtureVolumeID, value}
			read(query)
		}
		query.Set("volume_id", fixtureVolumeID)
		query.Set("name", "absent")
		read(query)
		query.Set("marker", hidden)
		status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusNotFound, status, "%s", body)
	}
}
