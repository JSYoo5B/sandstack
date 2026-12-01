package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudReadsConsoleWithEscapedServerIDDuringDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	baseline, err := servers.ShowConsoleOutput(ctx, clients.compute, fixtureServerID,
		servers.ShowConsoleOutputOpts{}).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixtureConsoleOutput, baseline)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, control := range []string{
		"/_sandstack/compute/servers/" + fixtureServerID + "/stale-detail",
		faultPath, unavailableControl,
	} {
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, _, body := request(t, instance, http.MethodPut, consoleControlPath, "boot\ncurrent\nlogin: ", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	escapedID := "%64" + fixtureServerID[1:]

	full, err := servers.ShowConsoleOutput(ctx, clients.compute, escapedID, servers.ShowConsoleOutputOpts{}).Extract()

	require.NoError(t, err)
	assert.Equal(t, "boot\ncurrent\nlogin: ", full)
	tail, err := servers.ShowConsoleOutput(ctx, clients.compute, escapedID, servers.ShowConsoleOutputOpts{Length: 1}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "login: ", tail)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", stale.Status)
	live := listComputeServers(t, clients.compute, "ERROR")
	require.Len(t, live, 1)
	assert.Equal(t, fixtureServerID, live[0].ID)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/console_output.py#L35-L49
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/console_output.py#L67-L73
func TestNovaConsoleOutputRouteDecodesServerIDOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	escapedID := "%64" + fixtureServerID[1:]
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, provider)} {
		t.Run(prefix, func(t *testing.T) {
			canonical := prefix + "/servers/" + fixtureServerID + "/action"
			escaped := prefix + "/servers/" + escapedID + "/action"
			for _, length := range []struct{ body, output string }{
				{`{}`, fixtureConsoleOutput},
				{`{"length":null}`, fixtureConsoleOutput},
				{`{"length":2}`, "cloud-init: modules:final finished\nfixture-server login: "},
				{`{"length":0}`, ""},
			} {
				payload := `{"os-getConsoleOutput":` + length.body + `}`
				status, _, baseline := request(t, instance, http.MethodPost, canonical, payload, auth)
				require.Equal(t, http.StatusOK, status, "%s", baseline)
				assert.JSONEq(t, fmt.Sprintf(`{"output":%q}`, length.output), string(baseline))

				status, headers, body := request(t, instance, http.MethodPost, escaped, payload, auth)

				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
				assert.Equal(t, "no-store", headers.Get("Cache-Control"))
				assert.JSONEq(t, string(baseline), string(body))
			}
		})
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	path := computePath + "/servers/" + escapedID + "/action"
	for _, rejected := range []struct {
		path, token, payload, kind string
		status                     int
	}{
		{path, "", `{"os-getConsoleOutput":{}}`, "unauthorized", http.StatusUnauthorized},
		{path, "invalid-token", `{"os-getConsoleOutput":{}}`, "unauthorized", http.StatusUnauthorized},
		{path, second.Token(), `{"os-getConsoleOutput":{}}`, "itemNotFound", http.StatusNotFound},
		{path, unscoped.Token(), `{"os-getConsoleOutput":{}}`, "forbidden", http.StatusForbidden},
		{computePath + "/servers/%2564" + fixtureServerID[1:] + "/action", provider.Token(), `{"os-getConsoleOutput":{}}`, "itemNotFound", http.StatusNotFound},
		{path, provider.Token(), `{"os-getConsoleOutput":{"length":-2}}`, "badRequest", http.StatusBadRequest},
		{path, provider.Token(), `{"os-getConsoleOutput":{"length":true}}`, "badRequest", http.StatusBadRequest},
		{path, provider.Token(), `{"os-getConsoleOutput":{"length":2.5}}`, "badRequest", http.StatusBadRequest},
	} {
		status, headers, body := request(t, instance, http.MethodPost, rejected.path, rejected.payload,
			map[string]string{"X-Auth-Token": rejected.token})
		requireNovaFault(t, rejected.status, rejected.kind, status, headers, body)
	}
}
