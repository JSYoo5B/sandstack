package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/neutron_plugins/services/l3
func TestSandboxStartsWithDefaultsForAutoAllocation(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	member, project := provider.Token(), routerProjectID(t, provider)
	send := func(method, path string, want int) string {
		t.Helper()
		status, body := networkPolicySend(t, instance, method, path, "", member)
		require.Equal(t, want, status, "%s", body)
		return string(body)
	}
	pool := func(id string) map[string]any {
		t.Helper()
		_, body := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/subnetpools/"+id, "", member)
		shown := map[string]any{}
		for _, name := range []string{"name", "prefixes", "default_prefixlen", "is_default", "shared", "ip_version"} {
			shown[name] = networkField(t, body, "subnetpool", name)
		}
		return shown
	}
	v4 := map[string]any{"name": "shared-default-subnetpool-v4", "prefixes": []any{"10.0.0.0/22"},
		"default_prefixlen": "26", "is_default": true, "shared": true, "ip_version": 4.0}
	v6 := map[string]any{"name": "shared-default-subnetpool-v6", "prefixes": []any{"fd4c:7a1e:5b00::/56"},
		"default_prefixlen": "64", "is_default": true, "shared": true, "ip_version": 6.0}

	assert.Equal(t, v4, pool(defaultSubnetPoolV4ID))
	assert.Equal(t, v6, pool(defaultSubnetPoolV6ID))
	send(http.MethodGet, autoTopologyPath+project, http.StatusOK)
	subnets := send(http.MethodGet, networkPath+"/v2.0/subnets?fields=cidr&fields=name", http.StatusOK)
	assert.Contains(t, subnets, `"cidr":"10.0.0.0/26"`)
	assert.Contains(t, subnets, `"cidr":"fd4c:7a1e:5b00::/64"`)

	before := send(http.MethodGet, networkPath+"/v2.0/subnetpools", http.StatusOK)
	send(http.MethodDelete, autoTopologyPath+project, http.StatusNoContent)
	clearNetworkDefaults(t, instance)
	status, _, _ := request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status)
	member = authenticate(t, instance).Token()
	assert.JSONEq(t, before, send(http.MethodGet, networkPath+"/v2.0/subnetpools", http.StatusOK))
}
