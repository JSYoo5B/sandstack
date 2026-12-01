package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1078-L1178
func TestGophercloudResizesEncodedServerPathsAndPreservesDetailFailure(t *testing.T) {
	for _, revert := range []bool{false, true} {
		t.Run(fmt.Sprintf("revert %t", revert), func(t *testing.T) {
			instance := startServer(t, "")
			clients := newBootClients(t, instance)
			prepareBootNetwork(t, clients.network)
			serverID := bootImageServer(t, clients.compute, "resize-path", fixtureImageID)
			encoded := strings.Replace(serverID, "-", "%2D", 1)
			ctx := t.Context()
			if revert {
				require.NoError(t, servers.Stop(ctx, clients.compute, encoded).ExtractErr())
			}
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			status, _, body := request(t, instance, http.MethodPut,
				"/_sandstack/compute/servers/"+serverID+"/unavailable-detail", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)

			require.NoError(t, servers.Resize(ctx, clients.compute, encoded,
				servers.ResizeOpts{FlavorRef: "2"}).ExtractErr())
			resized := listComputeServers(t, clients.compute, "VERIFY_RESIZE")
			require.Len(t, resized, 1)
			assert.Equal(t, serverID, resized[0].ID)
			assert.Equal(t, "2", resized[0].Flavor["id"])
			method, finalState, finalFlavor := "confirmResize", "ACTIVE", "2"
			if revert {
				require.NoError(t, servers.RevertResize(ctx, clients.compute, encoded).ExtractErr())
				method, finalState, finalFlavor = "revertResize", "SHUTOFF", "1"
			} else {
				require.NoError(t, servers.ConfirmResize(ctx, clients.compute, encoded).ExtractErr())
			}

			_, err := servers.Get(ctx, clients.compute, serverID).Extract()
			require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
			final, err := servers.Get(ctx, clients.compute, serverID).Extract()
			require.NoError(t, err)
			assert.Equal(t, finalState, final.Status)
			assert.Equal(t, finalFlavor, final.Flavor["id"])
			actions := serverActionNames(t, clients.compute, encoded)
			require.GreaterOrEqual(t, len(actions), 3)
			assert.Equal(t, []string{method, "resize"}, actions[:2])
		})
	}
}

// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L467-L526
func TestEncodedResizePathsPreserveStatusesScopeAndLiteralFlavorBody(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prefixes := []string{computePath, computePath + "/" + routerProjectID(t, provider)}
	for _, prefix := range prefixes {
		t.Run(prefix, func(t *testing.T) {
			serverID := bootImageServer(t, clients.compute, "resize-wire-path", fixtureImageID)
			encoded := strings.Replace(serverID, "-", "%2D", 1)
			path := prefix + "/servers/" + encoded + "/action"
			resize := `{"resize":{"flavorRef":"2"}}`
			for _, denied := range []struct {
				token  string
				status int
			}{
				{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
				{second.Token(), http.StatusNotFound}, {unscoped.Token(), http.StatusForbidden},
			} {
				// Foreign ownership is tested on the projectless route, avoiding URL-project mismatch.
				deniedPath := computePath + "/servers/" + encoded + "/action"
				status, _, body := request(t, instance, http.MethodPost, deniedPath, resize,
					map[string]string{"X-Auth-Token": denied.token})
				assert.Equal(t, denied.status, status, "%s", body)
			}
			for _, id := range []string{strings.Replace(serverID, "-", "%252D", 1), "missing%2Dserver"} {
				status, _, body := request(t, instance, http.MethodPost, prefix+"/servers/"+id+"/action", resize, auth)
				assert.Equal(t, http.StatusNotFound, status, "%s", body)
			}
			status, _, body := request(t, instance, http.MethodPost, path,
				`{"resize":{"flavorRef":"%32"}}`, auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Flavor %32 could not be found."}}`, string(body))
			for _, action := range []string{`{"confirmResize":null}`, `{"revertResize":null}`} {
				status, _, body := request(t, instance, http.MethodPost, path, action, auth)
				assert.Equal(t, http.StatusConflict, status, "%s", body)
			}
			require.NoError(t, servers.Lock(t.Context(), clients.compute, serverID).ExtractErr())
			status, _, body = request(t, instance, http.MethodPost, path, resize, auth)
			assert.Equal(t, http.StatusConflict, status, "%s", body)
			require.NoError(t, servers.Unlock(t.Context(), clients.compute, serverID).ExtractErr())

			for _, action := range []struct {
				body   string
				status int
			}{
				{resize, http.StatusAccepted},
				{`{"confirmResize":null}`, http.StatusNoContent},
				{`{"resize":{"flavorRef":"1"}}`, http.StatusAccepted},
				{`{"revertResize":null}`, http.StatusAccepted},
			} {
				status, headers, body := request(t, instance, http.MethodPost, path, action.body, auth)
				require.Equal(t, action.status, status, "%s", body)
				assert.Empty(t, body)
				assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
			}
			final, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
			require.NoError(t, err)
			assert.Equal(t, "ACTIVE", final.Status)
			assert.Equal(t, "2", final.Flavor["id"])
		})
	}
}
