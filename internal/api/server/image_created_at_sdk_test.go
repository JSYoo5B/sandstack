package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsCreatedImageRangeThenBootsSelectedImage(t *testing.T) {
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
			images.ReplaceImageTags{NewTags: []string{"created-poll"}},
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, imagedata.Upload(t.Context(), client, created.ID, strings.NewReader(qcow2Text(name+" bytes"))).ExtractErr())
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		require.Equal(t, images.ImageStatusActive, current.Status)
		return *current
	}
	old := create("created-old")
	// SDK ImageDateQuery uses RFC3339 seconds; separate fixtures at that boundary.
	checkpoint := old.CreatedAt.UTC().Truncate(time.Second).Add(time.Second)
	require.True(t, old.CreatedAt.Before(checkpoint))
	opts := images.ListOpts{
		Owner: old.Owner, Tags: []string{"created-poll"}, Status: images.ImageStatusActive, Limit: 1,
		CreatedAtQuery: &images.ImageDateQuery{Date: checkpoint, Filter: images.FilterGTE},
	}
	list := func() []images.Image {
		t.Helper()
		pages, err := images.List(client, opts).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	assert.Empty(t, list())
	if delay := time.Until(checkpoint); delay > 0 {
		require.LessOrEqual(t, delay, time.Second)
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal("test cancelled before SDK creation checkpoint")
		}
	}
	a, b := create("created-a"), create("created-b")
	require.False(t, a.CreatedAt.Before(checkpoint))
	require.False(t, b.CreatedAt.Before(a.CreatedAt))
	assert.Equal(t, []images.Image{b, a}, list())
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+b.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var selected images.Image
	callbacks := 0
	err := images.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := images.ExtractImages(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, b, selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "created-range boot", selected.ID)
	server, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", server.Status)
	assert.Equal(t, selected.ID, server.Image["id"])
	assert.Equal(t, []images.Image{b, a}, list())
	renamed, err := images.Update(t.Context(), client, selected.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "created-range renamed"},
	}).Extract()
	require.NoError(t, err)
	want := selected
	want.Name, want.UpdatedAt = "created-range renamed", renamed.UpdatedAt
	assert.Equal(t, &want, renamed)
	assert.Equal(t, []images.Image{*renamed, a}, list())
	_, err = images.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, renamed, recovered)
	for _, expected := range []images.Image{old, a} {
		current, err := images.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
