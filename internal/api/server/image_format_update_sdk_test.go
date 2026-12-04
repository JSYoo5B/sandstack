package server_test

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudCompletesQueuedImageFormatsBeforeUpload(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "format completion"}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, images.ImageStatusQueued, baseline.Status)
	require.Empty(t, baseline.ContainerFormat)
	require.Empty(t, baseline.DiskFormat)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	listed := func() images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{ID: created.ID}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		require.Len(t, found, 1)
		return found[0]
	}
	want := *baseline
	for _, property := range []images.UpdateImageProperty{
		{Op: images.ReplaceOp, Name: "container_format", Value: "bare"},
		{Op: images.ReplaceOp, Name: "disk_format", Value: "qcow2"},
	} {
		updated, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{property}).Extract()
		require.NoError(t, err)
		if property.Name == "container_format" {
			want.ContainerFormat = property.Value
		} else {
			want.DiskFormat = property.Value
		}
		want.UpdatedAt = updated.UpdatedAt
		assert.Equal(t, &want, updated)
		assert.Equal(t, want, listed())
	}
	payload := qcow2Bytes(0x51, 0x46, 0x49, 0xfb, 0, 0xff, 0x10, 0x80)
	require.NoError(t, imagedata.Upload(t.Context(), client, created.ID, bytes.NewReader(payload)).ExtractErr())
	active := listed()
	want.Status, want.SizeBytes = images.ImageStatusActive, int64(len(payload))
	want.VirtualSize = qcow2VirtualSize
	want.Checksum, want.UpdatedAt = fmt.Sprintf("%x", md5.Sum(payload)), active.UpdatedAt
	want.Properties = imageHashProperties(payload)
	assert.Equal(t, want, active)
	download := func() []byte {
		t.Helper()
		reader, err := imagedata.Download(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		data, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		return data
	}
	assert.Equal(t, payload, download())
	for _, property := range []images.UpdateImageProperty{
		{Op: images.ReplaceOp, Name: "container_format", Value: "bare"},
		{Op: images.ReplaceOp, Name: "disk_format", Value: "qcow2"},
	} {
		_, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{property}).Extract()
		require.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		assert.Equal(t, active, listed())
	}
	assert.Equal(t, payload, download())
	_, err = images.Get(t.Context(), client, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &active, recovered)
}
