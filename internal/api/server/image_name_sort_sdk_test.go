package server_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L672-L739
func TestGophercloudPagesImagesByNameAndReordersAfterRename(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	create := func(name string) images.Image {
		t.Helper()
		private := images.ImageVisibilityPrivate
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaFirst := create("zulu"), create("alpha")
	bravo, alphaLater := create("bravo"), create("alpha")
	require.False(t, alphaLater.CreatedAt.Before(alphaFirst.CreatedAt))
	opts := images.ListOpts{
		Owner: zulu.Owner, Name: "in:alpha,bravo,delta,zulu", Status: images.ImageStatusQueued,
		SortKey: "name", SortDir: "asc", Limit: 1,
	}
	list := func(options images.ListOpts) []images.Image {
		t.Helper()
		pages, err := images.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []images.Image{alphaFirst, alphaLater, bravo, zulu}, list(opts))
	descending := opts
	descending.SortDir = "desc"
	assert.Equal(t, []images.Image{zulu, bravo, alphaLater, alphaFirst}, list(descending))
	defaultDirection := opts
	defaultDirection.SortDir = ""
	assert.Equal(t, []images.Image{zulu, bravo, alphaLater, alphaFirst}, list(defaultDirection))
	directionOnly := opts
	directionOnly.SortKey = ""
	assert.Equal(t, []images.Image{zulu, alphaFirst, bravo, alphaLater}, list(directionOnly))
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+alphaFirst.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	callbacks := 0
	err := images.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := images.ExtractImages(page)
		require.NoError(t, err)
		assert.Equal(t, []images.Image{alphaFirst}, found)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	renamed, err := images.Update(t.Context(), client, alphaFirst.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "delta"},
	}).Extract()
	require.NoError(t, err)
	want := alphaFirst
	want.Name, want.UpdatedAt = "delta", renamed.UpdatedAt
	assert.Equal(t, &want, renamed)
	assert.Equal(t, []images.Image{alphaLater, bravo, *renamed, zulu}, list(opts))
	assert.Equal(t, []images.Image{zulu, *renamed, bravo, alphaLater}, list(descending))
	_, err = images.Get(t.Context(), client, alphaFirst.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, alphaFirst.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, renamed, recovered)
	for _, expected := range []images.Image{zulu, bravo, alphaLater} {
		current, err := images.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
