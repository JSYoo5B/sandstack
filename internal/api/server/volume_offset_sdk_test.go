package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudAppliesVolumeOffsetAfterMarkerOnEveryPage(t *testing.T) {
	f := createBootableFilterFixtures(t)
	baseline := []volumes.Volume{f.a, f.b, f.off}
	sort.Slice(baseline, func(i, j int) bool { return baseline[i].ID < baseline[j].ID })
	opts := volumes.ListOpts{Name: "boot choice", Status: "available", Sort: "id:asc", Limit: 1}
	list := func(client *gophercloud.ServiceClient, options volumes.ListOpts) []volumes.Volume {
		t.Helper()
		pages, err := volumes.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, baseline, list(f.client, opts))

	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+baseline[1].ID+"/unavailable-detail", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	opts.Offset = 1
	callbacks := 0
	err := volumes.List(f.client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		listed, err := volumes.ExtractVolumes(page)
		require.NoError(t, err)
		assert.Equal(t, []volumes.Volume{baseline[1]}, listed)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)

	// Native next links retain offset: the next request skips again after its marker.
	// Gophercloud follows those links without compensating for the repeated offset.
	assert.Equal(t, []volumes.Volume{baseline[1]}, list(f.client, opts))
	opts.Marker = baseline[0].ID
	assert.Equal(t, []volumes.Volume{baseline[2]}, list(f.client, opts))
	opts.Marker = ""
	for _, offset := range []int{len(baseline), len(baseline) + 1} {
		opts.Offset = offset
		assert.Empty(t, list(f.client, opts))
	}
	opts.Offset = 0
	assert.Equal(t, baseline, list(f.client, opts))

	bootable := true
	opts.Bootable, opts.Offset = &bootable, 1
	choices := []volumes.Volume{f.a, f.b}
	sort.Slice(choices, func(i, j int) bool { return choices[i].ID < choices[j].ID })
	assert.Equal(t, []volumes.Volume{choices[1]}, list(f.client, opts))
	opts.Offset = 0
	assert.Equal(t, []volumes.Volume{f.foreign}, list(f.secondary, opts))
	opts.Offset = 1
	assert.Empty(t, list(f.secondary, opts))

	_, err = volumes.Get(t.Context(), f.client, baseline[1].ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := volumes.Get(t.Context(), f.client, baseline[1].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &baseline[1], recovered)
	for _, expected := range []volumes.Volume{f.a, f.b, f.off, f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
