package server_test

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L129-L152
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L689-L718
func TestGophercloudTransfersImageDataWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	ctx := t.Context()
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "encoded binary transfer", DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)
	payload := qcow2Bytes(0x51, 0x46, 0x49, 0xfb, 0, 0xff, 0x10, 0x80, 0x7f)

	require.NoError(t, imagedata.Upload(ctx, client, escaped, bytes.NewReader(payload)).ExtractErr())

	reader, err := imagedata.Download(ctx, client, escaped).Extract()
	require.NoError(t, err)
	downloaded, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Equal(t, payload, downloaded)
	err = imagedata.Upload(ctx, client, escaped, strings.NewReader("must not replace data")).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = images.Get(ctx, client, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	active, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Status, want.Checksum = images.ImageStatusActive, fmt.Sprintf("%x", md5.Sum(payload))
	want.SizeBytes, want.UpdatedAt = int64(len(payload)), active.UpdatedAt
	want.VirtualSize = qcow2VirtualSize
	want.Properties = imageHashProperties(payload)
	assert.False(t, active.UpdatedAt.Before(baseline.UpdatedAt))
	assert.Equal(t, &want, active)
	reader, err = imagedata.Download(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	canonical, readErr := io.ReadAll(reader)
	closeErr = reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Equal(t, downloaded, canonical)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L490-L507
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L582-L592
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L628-L718
func TestGlanceImageDataRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			client := imageClients(t, provider)[0]
			private := images.ImageVisibilityPrivate
			created, err := images.Create(t.Context(), client, images.CreateOpts{
				Name: "wire encoded transfer", DiskFormat: "qcow2", ContainerFormat: "bare", Visibility: &private,
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical := imagesPath + "/" + created.ID + "/file"
			encoded := imagesPath + "/" + escaped + "/file"
			payload := string(qcow2Bytes(0, 0xff, 0x51, 0x46, 0x49, 0xfb, 0x10))
			auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream"}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token string
				status      int
			}{
				{encoded, "", http.StatusUnauthorized},
				{encoded, "invalid-token", http.StatusUnauthorized},
				{canonical, second.Token(), http.StatusNotFound},
				{encoded, second.Token(), http.StatusNotFound},
				{encoded, unscoped.Token(), http.StatusForbidden},
				{imagesPath + "/" + strings.Replace(created.ID, "-", "%252D", 1) + "/file", provider.Token(), http.StatusNotFound},
			} {
				sent := payload
				if method == http.MethodGet {
					sent = ""
				}
				status, headers, body := request(t, instance, method, denied.path, sent,
					map[string]string{"X-Auth-Token": denied.token, "Content-Type": "application/octet-stream"})
				require.Equal(t, denied.status, status, "%s", body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				if denied.status == http.StatusUnauthorized {
					assert.Equal(t, "Keystone", headers.Get("WWW-Authenticate"))
				}
			}
			if method == http.MethodPut {
				status, _, body := request(t, instance, method, encoded, payload,
					map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "text/plain"})
				require.Equal(t, http.StatusUnsupportedMediaType, status, "%s", body)
				status, headers, body := request(t, instance, method, encoded, payload, auth)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			} else {
				status, _, body := request(t, instance, method, encoded, "", auth)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				require.NoError(t, imagedata.Upload(t.Context(), client, created.ID, strings.NewReader(payload)).ExtractErr())
			}
			status, headers, body := request(t, instance, http.MethodGet, encoded, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, "application/octet-stream", headers.Get("Content-Type"))
			assert.Equal(t, strconv.Itoa(len(payload)), headers.Get("Content-Length"))
			assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(payload))), headers.Get("Content-MD5"))
			assert.Empty(t, headers.Get("Content-Range"))
			assert.Equal(t, []byte(payload), body)
			status, headers, body = request(t, instance, http.MethodGet, encoded, "",
				map[string]string{"X-Auth-Token": provider.Token(), "Range": "bytes=1-3"})
			require.Equal(t, http.StatusPartialContent, status, "%s", body)
			assert.Equal(t, "bytes 1-3/"+strconv.Itoa(len(payload)), headers.Get("Content-Range"))
			assert.Equal(t, "3", headers.Get("Content-Length"))
			assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(payload))), headers.Get("Content-MD5"))
			assert.Equal(t, []byte(payload[1:4]), body)
		})
	}
}

func TestGlanceEscapedImageDataPreservesVisibleForeignPermissions(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	ctx := t.Context()
	visibility := images.ImageVisibilityCommunity
	created, err := images.Create(ctx, clients[0], images.CreateOpts{
		Name: "visible transfer", Visibility: &visibility, DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)
	err = imagedata.Upload(ctx, clients[1], escaped, strings.NewReader("denied")).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	queued, err := images.Get(ctx, clients[0], created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, queued.Status)
	assert.Empty(t, queued.Checksum)
	payload := qcow2Bytes(0, 0xff, 0x51, 0x46)
	require.NoError(t, imagedata.Upload(ctx, clients[0], created.ID, bytes.NewReader(payload)).ExtractErr())
	reader, err := imagedata.Download(ctx, clients[1], escaped).Extract()
	require.NoError(t, err)
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Equal(t, payload, data)
}

// The one-shot failure is a SandStack control; image bytes and range handling
// follow the same Glance download path as the normal transfer.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L628-L715
func TestGophercloudRetriesEscapedImageDownloadAfterTransientFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	ctx := t.Context()
	read := func(id string) []byte {
		t.Helper()
		result := imagedata.Download(ctx, client, id)
		reader, err := result.Extract()
		require.NoError(t, err)
		data, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		assert.Equal(t, fixtureImageMD5, result.Header.Get("Content-MD5"))
		assert.Equal(t, fixtureImageMD5, fmt.Sprintf("%x", md5.Sum(data)))
		return data
	}
	baseline := read(fixtureImageID)
	require.Len(t, baseline, fixtureImageDataSize)
	metadata, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, unavailableImageDownloadControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	escaped := strings.Replace(fixtureImageID, "-", "%2D", 1)
	status, headers, body := request(t, instance, http.MethodGet, imagesPath+"/"+escaped+"/file", "",
		map[string]string{"X-Auth-Token": provider.Token(), "Range": "bytes=3-0"})
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, status, "%s", body)
	assert.Empty(t, headers.Get("Content-Range"))

	_, err = imagedata.Download(ctx, client, escaped).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	assert.Equal(t, baseline, read(escaped))
	recovered, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, metadata, recovered)
}
