package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudPollsUpdatedImagesAcrossSDKSecondBoundary(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	create := func(name string) images.Image {
		t.Helper()
		private := images.ImageVisibilityPrivate
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"updated-poll"}},
		}).Extract()
		require.NoError(t, err)
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	a, b, c := create("poll-a"), create("poll-b"), create("poll-c")
	require.False(t, b.CreatedAt.Before(a.CreatedAt))
	require.False(t, c.CreatedAt.Before(b.CreatedAt))
	require.False(t, b.UpdatedAt.Before(a.UpdatedAt))
	require.False(t, c.UpdatedAt.Before(b.UpdatedAt))
	list := func(checkpoint time.Time) []images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{
			Owner: a.Owner, Tags: []string{"updated-poll"}, Status: images.ImageStatusQueued, Limit: 1,
			UpdatedAtQuery: &images.ImageDateQuery{Date: checkpoint, Filter: images.FilterGTE},
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+a.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	baselineCheckpoint := a.UpdatedAt.UTC().Truncate(time.Second)
	assert.Equal(t, []images.Image{c, b, a}, list(baselineCheckpoint))
	// Gophercloud v2.15 formats ImageDateQuery with RFC3339, dropping subseconds.
	// Cross the next whole-second boundary before mutating the older image.
	checkpoint := c.UpdatedAt.UTC().Truncate(time.Second).Add(time.Second)
	assert.Empty(t, list(checkpoint))
	if delay := time.Until(checkpoint); delay > 0 {
		require.LessOrEqual(t, delay, time.Second)
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal("test cancelled before SDK checkpoint boundary")
		}
	}
	renamed, err := images.Update(t.Context(), client, a.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "poll-renamed"},
	}).Extract()
	require.NoError(t, err)
	require.False(t, renamed.UpdatedAt.Before(checkpoint))
	want := a
	want.Name, want.UpdatedAt = "poll-renamed", renamed.UpdatedAt
	assert.Equal(t, &want, renamed)
	assert.Equal(t, []images.Image{*renamed}, list(checkpoint))
	assert.Equal(t, []images.Image{c, b, *renamed}, list(baselineCheckpoint))
	_, err = images.Get(t.Context(), client, a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, renamed, recovered)
	for _, expected := range []images.Image{b, c} {
		current, err := images.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
