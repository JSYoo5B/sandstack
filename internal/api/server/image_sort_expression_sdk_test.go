package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1603-L1658
func TestGophercloudPagesImagesWithSingleSortExpressions(t *testing.T) {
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
	require.False(t, alphaFirst.CreatedAt.Before(zulu.CreatedAt))
	require.False(t, bravo.CreatedAt.Before(alphaFirst.CreatedAt))
	require.False(t, alphaLater.CreatedAt.Before(bravo.CreatedAt))
	list := func(expression, marker string) []images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{
			Owner: zulu.Owner, Name: "in:alpha,bravo,delta,zulu", Status: images.ImageStatusQueued,
			Sort: expression, Limit: 1, Marker: marker,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	nameAscending := []images.Image{alphaFirst, alphaLater, bravo, zulu}
	nameDescending := []images.Image{zulu, bravo, alphaLater, alphaFirst}
	createdAscending := []images.Image{zulu, alphaFirst, bravo, alphaLater}
	createdDescending := []images.Image{alphaLater, bravo, alphaFirst, zulu}
	assert.Equal(t, nameAscending, list("name:asc", ""))
	assert.Equal(t, nameDescending, list("name:desc", ""))
	assert.Equal(t, nameDescending, list("name", ""))
	assert.Equal(t, nameDescending, list("name:", ""))
	assert.Equal(t, createdAscending, list("created_at:asc", ""))
	assert.Equal(t, createdDescending, list("created_at:desc", ""))
	assert.Equal(t, nameAscending[1:], list("name:asc", alphaFirst.ID))
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+alphaFirst.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, createdAscending, list("created_at:asc", ""))
	renamed, err := images.Update(t.Context(), client, alphaFirst.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "delta"},
	}).Extract()
	require.NoError(t, err)
	want := alphaFirst
	want.Name, want.UpdatedAt = "delta", renamed.UpdatedAt
	assert.Equal(t, &want, renamed)
	assert.Equal(t, []images.Image{alphaLater, bravo, *renamed, zulu}, list("name:asc", ""))
	assert.Equal(t, []images.Image{zulu, *renamed, bravo, alphaLater}, list("created_at:asc", ""))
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
