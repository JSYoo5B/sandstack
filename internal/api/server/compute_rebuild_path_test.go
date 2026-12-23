package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1244-L1423
func TestGophercloudRebuildsEncodedServerAndPreservesAttachmentsAndDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "original-name", fixtureImageID)
	encoded := strings.Replace(serverID, "-", "%2D", 1)
	ctx := t.Context()
	attachment, err := volumeattach.Create(ctx, clients.compute, serverID,
		volumeattach.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/compute/servers/" + serverID
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	name := "rebuilt%2Dname"
	metadata := map[string]string{"literal-key": "value%2Fdata"}

	rebuilt, err := servers.Rebuild(ctx, clients.compute, encoded, servers.RebuildOpts{
		ImageRef: fixtureImageID, Name: name, Metadata: metadata, AdminPass: "chosen%2Dpassword",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, serverID, rebuilt.ID)
	assert.Equal(t, name, rebuilt.Name)
	assert.Equal(t, metadata, rebuilt.Metadata)
	assert.Equal(t, fixtureImageID, rebuilt.Image["id"])
	assert.Equal(t, "chosen%2Dpassword", rebuilt.AdminPass)
	var live *servers.Server
	for _, candidate := range listComputeServers(t, clients.compute, "ACTIVE") {
		if candidate.ID == serverID {
			live = &candidate
		}
	}
	require.NotNil(t, live)
	assert.Equal(t, name, live.Name)
	assert.Equal(t, metadata, live.Metadata)
	retained, err := volumeattach.Get(ctx, clients.compute, serverID, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, attachment, retained)

	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "original-name", stale.Name)
	status, _, body := request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, serverID, current.ID)
	assert.Equal(t, name, current.Name)
	assert.Equal(t, metadata, current.Metadata)
	assert.Equal(t, fixtureImageID, current.Image["id"])
}

func TestEncodedRebuildPathsPreserveBodyLocationAndGuards(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	payload := fmt.Sprintf(`{"rebuild":{"imageRef":%q,"name":"literal%%2Dname","metadata":{"literal-key":"value%%2Fpart"}}}`, fixtureImageID)
	for _, prefix := range []string{computePath, computePath + "/" + routerProjectID(t, provider)} {
		t.Run(prefix, func(t *testing.T) {
			serverID := bootImageServer(t, clients.compute, "rebuild-wire-path", fixtureImageID)
			encoded := strings.Replace(serverID, "-", "%2D", 1)
			path := prefix + "/servers/" + encoded + "/action"
			for _, denied := range []struct {
				token  string
				status int
			}{
				{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
				{second.Token(), http.StatusNotFound}, {unscoped.Token(), http.StatusForbidden},
			} {
				status, _, body := request(t, instance, http.MethodPost,
					computePath+"/servers/"+encoded+"/action", payload,
					map[string]string{"X-Auth-Token": denied.token})
				assert.Equal(t, denied.status, status, "%s", body)
			}
			for _, id := range []string{strings.Replace(serverID, "-", "%252D", 1), "missing%2Dserver"} {
				status, _, body := request(t, instance, http.MethodPost, prefix+"/servers/"+id+"/action", payload, auth)
				assert.Equal(t, http.StatusNotFound, status, "%s", body)
			}
			badImage := strings.Replace(fixtureImageID, "-", "%2D", 1)
			status, _, body := request(t, instance, http.MethodPost, path,
				fmt.Sprintf(`{"rebuild":{"imageRef":%q}}`, badImage), auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"badRequest":{"code":400,"message":"Invalid input for field/attribute imageRef. `+
				`Value: %[1]s. '%[1]s' is not a 'uuid'"}}`, badImage), string(body))

			require.NoError(t, servers.Lock(t.Context(), clients.compute, serverID).ExtractErr())
			status, _, body = request(t, instance, http.MethodPost, path, payload, auth)
			assert.Equal(t, http.StatusConflict, status, "%s", body)
			require.NoError(t, servers.Unlock(t.Context(), clients.compute, serverID).ExtractErr())
			require.NoError(t, servers.Pause(t.Context(), clients.compute, serverID).ExtractErr())
			status, _, body = request(t, instance, http.MethodPost, path, payload, auth)
			assert.Equal(t, http.StatusConflict, status, "%s", body)
			require.NoError(t, servers.Unpause(t.Context(), clients.compute, serverID).ExtractErr())

			status, headers, body := request(t, instance, http.MethodPost, path, payload, auth)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, instance.URL+prefix+"/servers/"+serverID, headers.Get("Location"))
			var response struct {
				Server servers.Server `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Equal(t, serverID, response.Server.ID)
			assert.Equal(t, "literal%2Dname", response.Server.Name)
			assert.Equal(t, map[string]string{"literal-key": "value%2Fpart"}, response.Server.Metadata)
			assert.Equal(t, fixtureImageID, response.Server.Image["id"])
		})
	}
}
