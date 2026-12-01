package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRenamesAndDeletesEscapedServerID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	escapedID := "%64" + fixtureServerID[1:]
	_, err := volumeattach.Create(ctx, clients.compute, fixtureServerID,
		volumeattach.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/compute/servers/" + fixtureServerID + "/unavailable-detail"
	status, _, body := request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	updated, err := servers.Update(ctx, clients.compute, escapedID, servers.UpdateOpts{Name: "literal%31-server"}).Extract()

	require.NoError(t, err)
	assert.Equal(t, fixtureServerID, updated.ID)
	assert.Equal(t, "literal%31-server", updated.Name)
	unchanged, err := servers.Update(ctx, clients.compute, escapedID, servers.UpdateOpts{}).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, unchanged)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	current, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated.Name, current.Name)
	assert.Equal(t, []servers.AttachedVolume{{ID: fixtureVolumeID}}, current.AttachedVolumes)
	require.NoError(t, servers.Lock(ctx, clients.compute, fixtureServerID).ExtractErr())
	locked, err := servers.Update(ctx, clients.compute, escapedID, servers.UpdateOpts{Name: "locked%32-server"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "locked%32-server", locked.Name)
	err = servers.Delete(ctx, clients.compute, escapedID).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	require.NoError(t, servers.Unlock(ctx, clients.compute, fixtureServerID).ExtractErr())
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	require.NoError(t, servers.Delete(ctx, clients.compute, escapedID).ExtractErr())

	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	available, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	assert.Empty(t, available.Attachments)
	status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L928-L962
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L978-L998
func TestNovaServerMutationRoutesDecodeIDOnce(t *testing.T) {
	for _, projectURL := range []bool{false, true} {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			name := method + " base URL"
			if projectURL {
				name = method + " project URL"
			}
			t.Run(name, func(t *testing.T) {
				instance := startServerWithSecondFixture(t, "")
				provider, foreign := authenticate(t, instance), authenticateSecond(t, instance)
				unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
				prefix := computePath
				if projectURL {
					prefix += "/" + tokenProjectID(t, provider)
				}
				canonical := computePath + "/servers/" + fixtureServerID
				encoded := prefix + "/servers/%64" + fixtureServerID[1:]
				auth := map[string]string{"X-Auth-Token": provider.Token()}
				payload, expected := `{"server":{"name":"wire%31-name"}}`, http.StatusOK
				if method == http.MethodDelete {
					payload, expected = "", http.StatusNoContent
				}
				for _, rejected := range []struct {
					path, token, kind string
					status            int
				}{
					{encoded, "", "unauthorized", http.StatusUnauthorized},
					{encoded, "invalid-token", "unauthorized", http.StatusUnauthorized},
					{computePath + "/servers/%64" + fixtureServerID[1:], foreign.Token(), "itemNotFound", http.StatusNotFound},
					{computePath + "/servers/%64" + fixtureServerID[1:], unscoped.Token(), "forbidden", http.StatusForbidden},
					{prefix + "/servers/%2564" + fixtureServerID[1:], provider.Token(), "itemNotFound", http.StatusNotFound},
				} {
					status, headers, body := request(t, instance, method, rejected.path, payload,
						map[string]string{"X-Auth-Token": rejected.token})
					requireNovaFault(t, rejected.status, rejected.kind, status, headers, body)
				}
				if method == http.MethodPut {
					for _, invalid := range []string{`{"server":{"name":""}}`, `{"server":{"name":" leading"}}`, `{"server":{"name":null}}`} {
						status, headers, body := request(t, instance, method, encoded, invalid, auth)
						requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
					}
				}

				status, headers, body := request(t, instance, method, encoded, payload, auth)

				require.Equal(t, expected, status, "%s", body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				if method == http.MethodDelete {
					assert.Empty(t, body)
					status, headers, body = request(t, instance, http.MethodGet, canonical, "", auth)
					requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
					return
				}
				requireJSON(t, headers)
				var renamed struct {
					Server struct{ ID, Name string } `json:"server"`
				}
				require.NoError(t, json.Unmarshal(body, &renamed))
				assert.Equal(t, fixtureServerID, renamed.Server.ID)
				assert.Equal(t, "wire%31-name", renamed.Server.Name)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				var current struct {
					Server struct{ ID, Name string } `json:"server"`
				}
				require.NoError(t, json.Unmarshal(body, &current))
				assert.Equal(t, renamed, current)
			})
		}
	}
}
