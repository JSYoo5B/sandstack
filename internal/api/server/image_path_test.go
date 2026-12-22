package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L587-L637
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L866-L942
func TestGophercloudManagesImageWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	ctx := t.Context()
	visibility := images.ImageVisibilityPrivate
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "initial", Visibility: &visibility, ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, images.ImageStatusQueued, baseline.Status)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)

	read, err := images.Get(ctx, client, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, baseline, read)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	renamed, err := images.Update(ctx, client, escaped, images.UpdateOpts{
		images.ReplaceImageName{NewName: "literal%2F-name"},
	}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Name, want.UpdatedAt = "literal%2F-name", renamed.UpdatedAt
	assert.False(t, renamed.UpdatedAt.Before(baseline.UpdatedAt))
	assert.Equal(t, &want, renamed)
	protected, err := images.Update(ctx, client, escaped, images.UpdateOpts{
		images.ReplaceImageProtected{NewProtected: true},
	}).Extract()
	require.NoError(t, err)
	want.Protected, want.UpdatedAt = true, protected.UpdatedAt
	assert.False(t, protected.UpdatedAt.Before(renamed.UpdatedAt))
	assert.Equal(t, &want, protected)

	_, err = images.Get(ctx, client, escaped).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, protected, recovered)
	err = images.Delete(ctx, client, escaped).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	canonical, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, protected, canonical)
	unprotected, err := images.Update(ctx, client, escaped, images.UpdateOpts{
		images.ReplaceImageProtected{NewProtected: false},
	}).Extract()
	require.NoError(t, err)
	want.Protected, want.UpdatedAt = false, unprotected.UpdatedAt
	assert.Equal(t, &want, unprotected)

	require.NoError(t, images.Delete(ctx, client, escaped).ExtractErr())

	_, err = images.Get(ctx, client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, listedImageIDs(t, client, images.ListOpts{ID: created.ID}))
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1507-L1550
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1756-L1776
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1845-L1853
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1876-L1877
func TestGlanceImageRoutesDecodeIDOnce(t *testing.T) {
	const patchType = "application/openstack-images-v2.1-json-patch"
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			client := imageClients(t, provider)[0]
			private := images.ImageVisibilityPrivate
			created, err := images.Create(t.Context(), client, images.CreateOpts{
				Name: "wire initial", Visibility: &private,
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical, encoded := imagesPath+"/"+created.ID, imagesPath+"/"+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": patchType}
			payload := ""
			if method == http.MethodPatch {
				payload = `[{"op":"replace","path":"/name","value":"wire%2F-name"}]`
			}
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
				status, headers, body := request(t, instance, method, denied.path, payload,
					map[string]string{"X-Auth-Token": denied.token, "Content-Type": patchType})
				require.Equal(t, denied.status, status, "%s", body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				if denied.status == http.StatusUnauthorized {
					assert.Equal(t, "Keystone", headers.Get("WWW-Authenticate"))
				}
			}
			if method == http.MethodPatch {
				status, headers, body := request(t, instance, method, encoded, payload,
					map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
				require.Equal(t, http.StatusUnsupportedMediaType, status, "%s", body)
				assert.Equal(t, "application/openstack-images-v2.0-json-patch, "+patchType, headers.Get("Accept-Patch"))
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			var expected map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(baseline, &expected))
			assert.NotContains(t, expected, "image")
			assert.JSONEq(t, `"`+created.ID+`"`, string(expected["id"]))
			assert.JSONEq(t, `"queued"`, string(expected["status"]))
			assert.JSONEq(t, `"private"`, string(expected["visibility"]))
			assert.JSONEq(t, `"/v2/images/`+created.ID+`"`, string(expected["self"]))
			assert.JSONEq(t, `"/v2/images/`+created.ID+`/file"`, string(expected["file"]))
			assert.JSONEq(t, `"/v2/schemas/image"`, string(expected["schema"]))

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				return
			}
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			var updated map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &updated))
			expected["name"] = json.RawMessage(`"wire%2F-name"`)
			expected["updated_at"] = updated["updated_at"]
			assert.Equal(t, expected, updated)
			status, _, canonicalBody := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", canonicalBody)
			assert.JSONEq(t, string(body), string(canonicalBody))
		})
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L176-L196
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L265-L296
func TestGlanceEscapedImagePathsPreserveVisibleForeignPermissions(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	visibility := images.ImageVisibilityCommunity
	created, err := images.Create(t.Context(), clients[0], images.CreateOpts{
		Name: "visible foreign image", Visibility: &visibility,
	}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(t.Context(), clients[1], created.ID).Extract()
	require.NoError(t, err)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)
	read, err := images.Get(t.Context(), clients[1], escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, read)
	_, err = images.Update(t.Context(), clients[1], escaped, images.UpdateOpts{
		images.ReplaceImageName{NewName: "denied"},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = images.Delete(t.Context(), clients[1], escaped).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	retained, err := images.Get(t.Context(), clients[0], created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, retained)
}
