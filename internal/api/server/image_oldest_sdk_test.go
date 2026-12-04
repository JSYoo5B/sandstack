package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudDeletesOldestOwnedQueuedUnprotectedImage(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, foreign := imageClients(t, provider)[0], imageClients(t, secondary)[0]
	create := func(client *gophercloud.ServiceClient, protected bool, visibility images.ImageVisibility) images.Image {
		t.Helper()
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: "cleanup choice", ContainerFormat: "bare", DiskFormat: "qcow2",
			Protected: &protected, Visibility: &visibility,
		}).Extract()
		require.NoError(t, err)
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	visibleForeign := create(foreign, false, images.ImageVisibilityCommunity)
	protected := create(client, true, images.ImageVisibilityPrivate)
	oldest := create(client, false, images.ImageVisibilityPrivate)
	remaining := create(client, false, images.ImageVisibilityPrivate)
	active := create(client, false, images.ImageVisibilityPrivate)
	require.False(t, oldest.CreatedAt.Before(visibleForeign.CreatedAt))
	require.False(t, oldest.CreatedAt.Before(protected.CreatedAt))
	require.False(t, remaining.CreatedAt.Before(oldest.CreatedAt))
	require.NoError(t, imagedata.Upload(t.Context(), client, active.ID, strings.NewReader(qcow2Text("active data"))).ExtractErr())
	activeView, err := images.Get(t.Context(), client, active.ID).Extract()
	require.NoError(t, err)
	unprotected := false
	opts := protectedImageListOpts{
		ListOpts: images.ListOpts{
			Name: "cleanup choice", Status: images.ImageStatusQueued, Owner: oldest.Owner,
			Visibility: images.ImageVisibility("all"), SortKey: "created_at", SortDir: "asc", Limit: 1,
		},
		Protected: &unprotected,
	}
	first := func(options protectedImageListOpts, want images.Image) {
		t.Helper()
		callbacks := 0
		err := images.List(client, options).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			found, err := images.ExtractImages(page)
			require.NoError(t, err)
			assert.Equal(t, []images.Image{want}, found)
			return false, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, callbacks)
	}
	list := func(options protectedImageListOpts) []images.Image {
		t.Helper()
		pages, err := images.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+remaining.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	first(opts, oldest)
	assert.Equal(t, []images.Image{oldest, remaining}, list(opts))
	withoutOwner := opts
	withoutOwner.Owner = ""
	first(withoutOwner, visibleForeign)
	descending := opts
	descending.SortDir = "desc"
	assert.Equal(t, []images.Image{remaining, oldest}, list(descending))
	defaultOrder := opts
	defaultOrder.SortKey, defaultOrder.SortDir = "", ""
	assert.Equal(t, []images.Image{remaining, oldest}, list(defaultOrder))

	require.NoError(t, images.Delete(t.Context(), client, oldest.ID).ExtractErr())
	_, err = images.Get(t.Context(), client, oldest.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	first(opts, remaining)
	assert.Equal(t, []images.Image{remaining}, list(opts))
	_, err = images.Get(t.Context(), client, remaining.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, remaining.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &remaining, recovered)
	for _, expected := range []images.Image{protected, *activeView} {
		current, err := images.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
	foreignView, err := images.Get(t.Context(), foreign, visibleForeign.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &visibleForeign, foreignView)
}
