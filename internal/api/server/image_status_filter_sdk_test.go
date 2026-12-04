package server_test

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsLiveImageStatusMembershipAcrossUpload(t *testing.T) {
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
	a, b := create("upload candidate"), create("queued candidate")
	list := func(status string) []images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{
			Name: `in:"upload candidate","queued candidate"`, Owner: a.Owner,
			Status: images.ImageStatus(status), Limit: 1,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	assert.ElementsMatch(t, []images.Image{a, b}, list("in:queued,active"))
	assert.ElementsMatch(t, []images.Image{a, b}, list("eq:queued"))
	assert.Empty(t, list("eq:active"))
	assert.Empty(t, list("not-a-status"))
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+a.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.ElementsMatch(t, []images.Image{a, b}, list("in:active,queued"))
	payload := qcow2Bytes(0x51, 0x46, 0x49, 0xfb, 0, 0xff, 0x10)
	require.NoError(t, imagedata.Upload(t.Context(), client, a.ID, bytes.NewReader(payload)).ExtractErr())
	active := list("eq:active")
	require.Len(t, active, 1)
	want := a
	want.Status, want.SizeBytes = images.ImageStatusActive, int64(len(payload))
	want.VirtualSize = qcow2VirtualSize
	want.Checksum, want.UpdatedAt = fmt.Sprintf("%x", md5.Sum(payload)), active[0].UpdatedAt
	want.Properties = imageHashProperties(payload)
	assert.Equal(t, want, active[0])
	assert.Equal(t, []images.Image{b}, list("eq:queued"))
	assert.ElementsMatch(t, []images.Image{want, b}, list("in:queued,active"))
	assert.Empty(t, list("in:deleted,unknown"))
	_, err := images.Get(t.Context(), client, a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, recovered)
	unchanged, err := images.Get(t.Context(), client, b.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &b, unchanged)
}
