package server_test

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudUpdatesImageStringAnnotationsAcrossUpload(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "annotated image", ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	want := *baseline
	want.Properties = maps.Clone(baseline.Properties)
	if want.Properties == nil {
		want.Properties = make(map[string]any)
	}
	listed := func() images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{ID: created.ID}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		require.Len(t, found, 1)
		return found[0]
	}
	patch := func(op images.UpdateOp, key, value string) {
		t.Helper()
		updated, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: op, Name: key, Value: value},
		}).Extract()
		require.NoError(t, err)
		if op == images.RemoveOp {
			delete(want.Properties, key)
		} else {
			want.Properties[key] = value
		}
		want.UpdatedAt = updated.UpdatedAt
		assert.Equal(t, &want, updated)
		assert.Equal(t, want, listed())
	}
	patch(images.AddOp, "role", "boot%2F+主")
	patch(images.AddOp, "role", "overwritten%2F+値")
	patch(images.AddOp, "annotation", strings.Repeat("界", 300)+"%2F+\n literal ")
	patch(images.ReplaceOp, "role", "worker%2F+役割")
	patch(images.RemoveOp, "role", "")
	for _, op := range []images.UpdateOp{images.ReplaceOp, images.RemoveOp} {
		_, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: op, Name: "role", Value: "must not publish"},
		}).Extract()
		require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
		assert.ErrorContains(t, err, "Property role does not exist.")
		assert.Equal(t, want, listed())
	}

	payload := qcow2Bytes(0x51, 0x46, 0x49, 0xfb, 0, 0xff, 0x10)
	require.NoError(t, imagedata.Upload(t.Context(), client, created.ID, bytes.NewReader(payload)).ExtractErr())
	active := listed()
	want.Status, want.SizeBytes = images.ImageStatusActive, int64(len(payload))
	want.VirtualSize = qcow2VirtualSize
	want.Checksum, want.UpdatedAt = fmt.Sprintf("%x", md5.Sum(payload)), active.UpdatedAt
	maps.Copy(want.Properties, imageHashProperties(payload))
	assert.Equal(t, want, active)
	patch(images.AddOp, "active_note", "download%2F+safe")
	patch(images.RemoveOp, "active_note", "")
	reader, err := imagedata.Download(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	downloaded, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Equal(t, payload, downloaded)
	assert.Equal(t, want, listed())
	_, err = images.Get(t.Context(), client, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, recovered)
}
