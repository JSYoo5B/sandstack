package server_test

import (
	"bytes"
	"crypto/md5"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L341-L427
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L317-L387
func TestGophercloudStagesAndImportsImageWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, ctx := imageClients(t, provider)[0], t.Context()
	private := images.ImageVisibilityPrivate
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "encoded import", Visibility: &private, DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)
	payload := qcow2Bytes(0, 0xff, 0x51, 0x46, 0x49, 0xfb, 0x10)
	armDetailFailure := func() {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut,
			"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	retryDetail := func() *images.Image {
		t.Helper()
		_, err := images.Get(ctx, client, created.ID).Extract()
		require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
		read, err := images.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		return read
	}
	armDetailFailure()

	require.NoError(t, imagedata.Stage(ctx, client, escaped, bytes.NewReader(payload)).ExtractErr())

	status, _, body := request(t, instance, http.MethodGet, imagesPath+"/"+created.ID+"/file", "",
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	staged := retryDetail()
	want := *baseline
	want.Status, want.SizeBytes, want.UpdatedAt = images.ImageStatusUploading, int64(len(payload)), staged.UpdatedAt
	assert.False(t, staged.UpdatedAt.Before(baseline.UpdatedAt))
	assert.Equal(t, &want, staged)
	armDetailFailure()

	require.NoError(t, imageimport.Create(ctx, client, escaped, imageimport.CreateOpts{
		Name: imageimport.GlanceDirectMethod,
	}).ExtractErr())

	active := retryDetail()
	want.Status, want.Checksum = images.ImageStatusActive, fmt.Sprintf("%x", md5.Sum(payload))
	want.UpdatedAt = active.UpdatedAt
	want.VirtualSize = qcow2VirtualSize
	want.Properties = map[string]any{
		"os_hash_algo": "sha512", "os_hash_value": fmt.Sprintf("%x", sha512.Sum512(payload)),
		"os_glance_importing_to_stores": "", "os_glance_failed_import": "",
	}
	assert.False(t, active.UpdatedAt.Before(staged.UpdatedAt))
	assert.Equal(t, &want, active)
	reader, err := imagedata.Download(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Equal(t, payload, data)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L594-L607
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L720-L721
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L430-L439
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1696-L1727
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1879-L1880
func TestGlanceStageAndImportRoutesDecodeIDOnce(t *testing.T) {
	for _, operation := range []string{"stage", "import"} {
		t.Run(operation, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			client, ctx := imageClients(t, provider)[0], t.Context()
			private := images.ImageVisibilityPrivate
			created, err := images.Create(ctx, client, images.CreateOpts{
				Name: "wire encoded import", Visibility: &private, DiskFormat: "qcow2", ContainerFormat: "bare",
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical, encoded := imagesPath+"/"+created.ID, imagesPath+"/"+escaped
			method, mediaType := http.MethodPut, "application/octet-stream"
			payload, code := qcow2Text("staged%2F-data"), http.StatusNoContent
			if operation == "import" {
				require.NoError(t, imagedata.Stage(ctx, client, created.ID, strings.NewReader(payload)).ExtractErr())
				method, mediaType = http.MethodPost, "application/json"
				payload, code = `{"method":{"name":"glance-direct"}}`, http.StatusAccepted
			}
			baseline, err := images.Get(ctx, client, created.ID).Extract()
			require.NoError(t, err)
			auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": mediaType}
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
				{imagesPath + "/" + strings.Replace(created.ID, "-", "%252D", 1), provider.Token(), http.StatusNotFound},
			} {
				status, headers, body := request(t, instance, method, denied.path+"/"+operation, payload,
					map[string]string{"X-Auth-Token": denied.token, "Content-Type": mediaType})
				require.Equal(t, denied.status, status, "%s", body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				if denied.status == http.StatusUnauthorized {
					assert.Equal(t, "Keystone", headers.Get("WWW-Authenticate"))
				}
			}
			if operation == "stage" {
				status, _, body := request(t, instance, method, encoded+"/stage", payload,
					map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "text/plain"})
				require.Equal(t, http.StatusUnsupportedMediaType, status, "%s", body)
			} else {
				status, _, body := request(t, instance, method, encoded+"/import",
					`{"method":{"name":"glance%2Ddirect"}}`, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assert.Equal(t, "Unknown import method name 'glance%2Ddirect'.", glanceErrorMessage(t, body))
				status, _, body = request(t, instance, method, encoded+"/import",
					`{"method":{"name":"glance-direct","uri":"literal%2F-uri"},"all_stores_must_succeed":false}`, auth)
				assert.Equal(t, http.StatusBadRequest, status, "%s", body)
				assert.Equal(t, "All_stores_must_succeed can only be set with enabled_backends literal%2F-uri", glanceErrorMessage(t, body))
			}
			retained, err := images.Get(ctx, client, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, baseline, retained)

			status, headers, body := request(t, instance, method, encoded+"/"+operation, payload, auth)

			require.Equal(t, code, status, "%s", body)
			assert.Empty(t, body)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			current, err := images.Get(ctx, client, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, baseline.ID, current.ID)
			assert.Equal(t, baseline.Name, current.Name)
			assert.Equal(t, baseline.Owner, current.Owner)
			assert.EqualValues(t, len(qcow2Text("staged%2F-data")), current.SizeBytes)
			if operation == "stage" {
				assert.Equal(t, images.ImageStatusUploading, current.Status)
				assert.Empty(t, current.Checksum)
			} else {
				assert.Equal(t, images.ImageStatusActive, current.Status)
				assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(qcow2Text("staged%2F-data")))), current.Checksum)
			}
		})
	}
}

func TestGlanceEscapedStageAndImportPreserveVisibleForeignPermissions(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients, ctx := imageClients(t, provider, second), t.Context()
	community := images.ImageVisibilityCommunity
	created, err := images.Create(ctx, clients[0], images.CreateOpts{
		Name: "visible import", Visibility: &community, DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)
	err = imagedata.Stage(ctx, clients[1], escaped, strings.NewReader("denied")).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	require.NoError(t, imagedata.Stage(ctx, clients[0], created.ID, strings.NewReader(qcow2Text("owned bytes"))).ExtractErr())
	baseline, err := images.Get(ctx, clients[0], created.ID).Extract()
	require.NoError(t, err)
	err = imageimport.Create(ctx, clients[1], escaped, imageimport.CreateOpts{
		Name: imageimport.GlanceDirectMethod,
	}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	retained, err := images.Get(ctx, clients[0], created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, retained)
}
