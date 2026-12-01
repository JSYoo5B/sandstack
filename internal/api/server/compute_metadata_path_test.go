package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesMetadataWithEscapedServerID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	escapedID := "%64" + fixtureServerID[1:]
	const key = "part name:alpha"
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+fixtureServerID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	replaced, err := servers.ResetMetadata(ctx, clients.compute, escapedID,
		servers.MetadataOpts{"retained": "keep", key: "original"}).Extract()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"retained": "keep", key: "original"}, replaced)
	merged, err := servers.UpdateMetadata(ctx, clients.compute, escapedID,
		servers.MetadataOpts{"added": "new"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"retained": "keep", key: "original", "added": "new"}, merged)
	item, err := servers.CreateMetadatum(ctx, clients.compute, escapedID,
		servers.MetadatumOpts{key: "updated"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{key: "updated"}, item)
	item, err = servers.Metadatum(ctx, clients.compute, escapedID, key).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{key: "updated"}, item)
	require.NoError(t, servers.DeleteMetadatum(ctx, clients.compute, escapedID, key).ExtractErr())
	for _, id := range []string{escapedID, fixtureServerID} {
		metadata, err := servers.Metadata(ctx, clients.compute, id).Extract()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"retained": "keep", "added": "new"}, metadata)
	}
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	current, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"retained": "keep", "added": "new"}, current.Metadata)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/server_metadata.py#L55-L117
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/server_metadata.py#L133-L166
func TestNovaMetadataRoutesDecodeServerIDOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	canonical := computePath + "/servers/" + fixtureServerID + "/metadata"
	escapedID := "%64" + fixtureServerID[1:]
	seed := `{"metadata":{"alpha":"one","retained":"stay"}}`
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, provider)} {
		for _, tc := range []struct {
			name, method, suffix, payload, response, after string
			status                                         int
		}{
			{"get full", http.MethodGet, "", "", seed, seed, http.StatusOK},
			{"merge", http.MethodPost, "", `{"metadata":{"beta":"two"}}`,
				`{"metadata":{"alpha":"one","retained":"stay","beta":"two"}}`,
				`{"metadata":{"alpha":"one","retained":"stay","beta":"two"}}`, http.StatusOK},
			{"replace", http.MethodPut, "", `{"metadata":{"beta":"two"}}`,
				`{"metadata":{"beta":"two"}}`, `{"metadata":{"beta":"two"}}`, http.StatusOK},
			{"get item", http.MethodGet, "/%61lpha", "", `{"meta":{"alpha":"one"}}`, seed, http.StatusOK},
			{"put item", http.MethodPut, "/%61lpha", `{"meta":{"alpha":"two"}}`,
				`{"meta":{"alpha":"two"}}`, `{"metadata":{"alpha":"two","retained":"stay"}}`, http.StatusOK},
			{"delete item", http.MethodDelete, "/%61lpha", "", "", `{"metadata":{"retained":"stay"}}`, http.StatusNoContent},
		} {
			t.Run(prefix+" "+tc.name, func(t *testing.T) {
				status, _, body := request(t, instance, http.MethodPut, canonical, seed, auth)
				require.Equal(t, http.StatusOK, status, "%s", body)

				status, headers, body := request(t, instance, tc.method,
					prefix+"/servers/"+escapedID+"/metadata"+tc.suffix, tc.payload, auth)

				require.Equal(t, tc.status, status, "%s", body)
				if tc.response == "" {
					assert.Empty(t, body)
				} else {
					requireJSON(t, headers)
					assert.JSONEq(t, tc.response, string(body))
				}
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				assert.JSONEq(t, tc.after, string(body))
			})
		}
	}
	status, _, body := request(t, instance, http.MethodPut, canonical, seed, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	for _, rejected := range []struct {
		method, path, payload, token, kind string
		status                             int
	}{
		{http.MethodGet, computePath + "/servers/%2564" + fixtureServerID[1:] + "/metadata", "", provider.Token(), "itemNotFound", http.StatusNotFound},
		{http.MethodPut, computePath + "/servers/" + escapedID + "/metadata/alpha", `{"meta":{"other":"changed"}}`, provider.Token(), "badRequest", http.StatusBadRequest},
		{http.MethodPut, computePath + "/servers/" + escapedID + "/metadata/alpha", `{"meta":{"alpha":"changed"}}`, "invalid-token", "unauthorized", http.StatusUnauthorized},
		{http.MethodPut, computePath + "/" + tokenProjectID(t, second) + "/servers/" + escapedID + "/metadata/alpha", `{"meta":{"alpha":"changed"}}`, second.Token(), "itemNotFound", http.StatusNotFound},
		{http.MethodPut, computePath + "/servers/" + escapedID + "/metadata/" + url.PathEscape("part/name%2B+"),
			fmt.Sprintf(`{"meta":{%q:"changed"}}`, "part/name%2B+"), provider.Token(), "badRequest", http.StatusBadRequest},
	} {
		status, headers, body := request(t, instance, rejected.method, rejected.path, rejected.payload,
			map[string]string{"X-Auth-Token": rejected.token})
		requireNovaFault(t, rejected.status, rejected.kind, status, headers, body)
	}
	status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, seed, string(body))
}
