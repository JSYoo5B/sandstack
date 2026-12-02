package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNovaDiskConfigurationProjectionWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).compute
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "compute 2.1"}
	prefixes := []string{computePath, computePath + "/" + tokenProjectID(t, provider)}
	assertViews := func(want string) {
		t.Helper()
		for _, prefix := range prefixes {
			status, headers, body := request(t, instance, http.MethodGet, prefix+"/servers/"+fixtureServerID, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			var response struct {
				Server map[string]json.RawMessage `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.Contains(t, response.Server, "OS-DCF:diskConfig")
			var mode string
			require.NoError(t, json.Unmarshal(response.Server["OS-DCF:diskConfig"], &mode))
			assert.Equal(t, want, mode)
			status, headers, body = request(t, instance, http.MethodGet, prefix+"/servers/detail", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var page struct {
				Servers []map[string]json.RawMessage `json:"servers"`
			}
			require.NoError(t, json.Unmarshal(body, &page))
			require.Len(t, page.Servers, 1)
			require.Contains(t, page.Servers[0], "OS-DCF:diskConfig")
			var listMode string
			require.NoError(t, json.Unmarshal(page.Servers[0]["OS-DCF:diskConfig"], &listMode))
			assert.Equal(t, want, listMode)
			status, headers, body = request(t, instance, http.MethodGet, prefix+"/servers", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var summary struct {
				Servers []map[string]json.RawMessage `json:"servers"`
			}
			require.NoError(t, json.Unmarshal(body, &summary))
			require.Len(t, summary.Servers, 1)
			assert.Len(t, summary.Servers[0], 3)
			for _, field := range []string{"id", "name", "links"} {
				assert.Contains(t, summary.Servers[0], field)
			}
			assert.NotContains(t, summary.Servers[0], "OS-DCF:diskConfig")
		}
	}
	assertViews("MANUAL")
	_, err := servers.Rebuild(t.Context(), client, fixtureServerID, servers.RebuildOpts{ImageRef: fixtureImageID, DiskConfig: servers.Auto}).Extract()
	require.NoError(t, err)
	assertViews("AUTO")
	foreign := map[string]string{"X-Auth-Token": second.Token(), "OpenStack-API-Version": "compute 2.1"}
	status, headers, body := request(t, instance, http.MethodGet, computePath+"/servers/"+fixtureServerID, "", foreign)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
	status, headers, body = request(t, instance, http.MethodGet, computePath+"/servers/detail", "", foreign)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"servers":[]}`, string(body))
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, test := range []struct {
		token  string
		status int
		kind   string
	}{
		{"", http.StatusUnauthorized, "unauthorized"},
		{"invalid-token", http.StatusUnauthorized, "unauthorized"},
		{unscoped.Token(), http.StatusForbidden, "forbidden"},
	} {
		status, headers, body := request(t, instance, http.MethodGet, computePath+"/servers/"+fixtureServerID, "",
			map[string]string{"X-Auth-Token": test.token, "OpenStack-API-Version": "compute 2.1"})
		requireNovaFault(t, test.status, test.kind, status, headers, body)
	}
}
