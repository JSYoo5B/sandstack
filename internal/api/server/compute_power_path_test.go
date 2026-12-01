package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudChangesPowerWithEscapedServerID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	id := "%64" + fixtureServerID[1:]
	_, err := volumeattach.Create(ctx, clients.compute, fixtureServerID,
		volumeattach.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, unavailableControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	err = servers.Lock(ctx, clients.compute, id).ExtractErr()

	require.NoError(t, err)
	err = servers.Stop(ctx, clients.compute, id).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	require.NoError(t, servers.Unlock(ctx, clients.compute, id).ExtractErr())
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	checkState := func(status string) {
		t.Helper()
		server, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
		require.NoError(t, err)
		assert.Equal(t, status, server.Status)
		assert.Equal(t, []servers.AttachedVolume{{ID: fixtureVolumeID}}, server.AttachedVolumes)
	}
	checkState("ACTIVE")
	require.NoError(t, servers.Stop(ctx, clients.compute, id).ExtractErr())
	checkState("SHUTOFF")
	require.NoError(t, servers.Start(ctx, clients.compute, id).ExtractErr())
	checkState("ACTIVE")
	for _, reboot := range []servers.RebootMethod{servers.SoftReboot, servers.HardReboot} {
		require.NoError(t, servers.Reboot(ctx, clients.compute, id, servers.RebootOpts{Type: reboot}).ExtractErr())
		checkState("ACTIVE")
	}
	require.NoError(t, servers.Pause(ctx, clients.compute, id).ExtractErr())
	checkState("PAUSED")
	require.NoError(t, servers.Unpause(ctx, clients.compute, id).ExtractErr())
	checkState("ACTIVE")
	require.NoError(t, servers.Suspend(ctx, clients.compute, id).ExtractErr())
	checkState("SUSPENDED")
	require.NoError(t, servers.Resume(ctx, clients.compute, id).ExtractErr())
	checkState("ACTIVE")
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1134-L1165
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1541-L1580
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/pause_server.py#L33-L73
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/suspend_server.py#L32-L74
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/lock_server.py#L31-L64
func TestNovaPowerActionRoutesDecodeServerIDOnce(t *testing.T) {
	for _, projectURL := range []bool{false, true} {
		for _, action := range []struct{ name, setup, body string }{
			{"lock", "", `{"lock":null}`},
			{"unlock", `{"lock":null}`, `{"unlock":null}`},
			{"stop", "", `{"os-stop":null}`},
			{"start", `{"os-stop":null}`, `{"os-start":null}`},
			{"soft reboot", "", `{"reboot":{"type":"SOFT"}}`},
			{"hard reboot", "", `{"reboot":{"type":"HARD"}}`},
			{"pause", "", `{"pause":null}`},
			{"unpause", `{"pause":null}`, `{"unpause":null}`},
			{"suspend", "", `{"suspend":null}`},
			{"resume", `{"suspend":null}`, `{"resume":null}`},
		} {
			name := action.name + " base URL"
			if projectURL {
				name = action.name + " project URL"
			}
			t.Run(name, func(t *testing.T) {
				instance := startServer(t, "")
				provider := authenticate(t, instance)
				auth := map[string]string{"X-Auth-Token": provider.Token()}
				if action.setup != "" {
					status, _, body := request(t, instance, http.MethodPost,
						computePath+"/servers/"+fixtureServerID+"/action", action.setup, auth)
					require.Equal(t, http.StatusAccepted, status, "%s", body)
				}
				prefix := computePath
				if projectURL {
					prefix += "/" + tokenProjectID(t, provider)
				}

				status, headers, body := request(t, instance, http.MethodPost,
					prefix+"/servers/%64"+fixtureServerID[1:]+"/action", action.body, auth)

				require.Equal(t, http.StatusAccepted, status, "%s", body)
				assert.Empty(t, body)
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
			})
		}
	}
}

func TestNovaEscapedPowerActionRejectionBoundaries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, foreign := authenticate(t, instance), authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	path := computePath + "/servers/%64" + fixtureServerID[1:] + "/action"
	for _, rejected := range []struct {
		path, token, body, kind string
		status                  int
	}{
		{path, "", `{"os-stop":null}`, "unauthorized", http.StatusUnauthorized},
		{path, "invalid-token", `{"os-stop":null}`, "unauthorized", http.StatusUnauthorized},
		{path, foreign.Token(), `{"os-stop":null}`, "itemNotFound", http.StatusNotFound},
		{path, unscoped.Token(), `{"os-stop":null}`, "forbidden", http.StatusForbidden},
		{computePath + "/servers/%2564" + fixtureServerID[1:] + "/action", provider.Token(), `{"os-stop":null}`, "itemNotFound", http.StatusNotFound},
		{path, provider.Token(), `{"reboot":{"type":"INVALID"}}`, "badRequest", http.StatusBadRequest},
		{path, provider.Token(), `{"unpause":null}`, "conflictingRequest", http.StatusConflict},
	} {
		status, headers, body := request(t, instance, http.MethodPost, rejected.path, rejected.body,
			map[string]string{"X-Auth-Token": rejected.token})
		requireNovaFault(t, rejected.status, rejected.kind, status, headers, body)
	}
}
