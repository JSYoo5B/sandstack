package server_test

import (
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L186
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestGophercloudDefaultsVolumePagesToNewestCreationOrder(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	var creationOrder []volumes.Volume
	create := func() {
		t.Helper()
		created, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
			Name: "default order choice", Size: 1,
		}, nil).Extract()
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		current, err := volumes.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		if len(creationOrder) > 0 {
			require.True(t, creationOrder[len(creationOrder)-1].CreatedAt.Before(current.CreatedAt))
		}
		creationOrder = append(creationOrder, *current)
	}
	for range 6 {
		create()
	}
	ids := func(records []volumes.Volume) []string {
		result := make([]string, len(records))
		for i, record := range records {
			result[i] = record.ID
		}
		return result
	}
	var newest, byID []volumes.Volume
	for {
		newest = slices.Clone(creationOrder)
		slices.Reverse(newest)
		byID = slices.Clone(creationOrder)
		sort.Slice(byID, func(i, j int) bool { return byID[i].ID < byID[j].ID })
		if !slices.Equal(ids(newest), ids(byID)) {
			break
		}
		// Keep this regression meaningful even if random IDs initially mirror time.
		require.Less(t, len(creationOrder), 12)
		create()
	}
	list := func(sort string) ([]volumes.Volume, error) {
		pages, err := volumes.List(client, volumes.ListOpts{
			Name: "default order choice", Status: "available", Limit: 1, Sort: sort,
		}).AllPages(t.Context())
		if err != nil {
			return nil, err
		}
		return volumes.ExtractVolumes(pages)
	}
	listed, err := list("")
	require.NoError(t, err)
	require.Equal(t, ids(newest), ids(listed))
	assert.Equal(t, newest, listed)
	listed, err = list("created_at:desc")
	require.NoError(t, err)
	assert.Equal(t, newest, listed)
	listed, err = list("id:asc")
	require.NoError(t, err)
	assert.Equal(t, byID, listed)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/projects/"+volumeProjectID(t, provider)+"/unavailable-list", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = list("")
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	// A new SDK pager explicitly retries the same omitted-sort query.
	listed, err = list("")
	require.NoError(t, err)
	assert.Equal(t, newest, listed)
	for _, expected := range creationOrder {
		current, err := volumes.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
