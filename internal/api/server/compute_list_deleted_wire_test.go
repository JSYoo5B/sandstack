package server_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L259-L283
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L595-L601
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L13-L80
func TestNovaListsDeletedServers(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := adminComputeClient(t, instance, "2.73")
	admin.ProviderClient.TokenID, _ = primaryComputeToken(t, instance)
	ctx := t.Context()
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	require.NoError(t, servers.Delete(ctx, admin, fixtureServerID).ExtractErr())
	admin.ProviderClient.TokenID = issueAdminToken(t, instance, "").ID
	list := func(token, query string) []map[string]any {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.73", http.MethodGet, "/servers/detail?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s: %s", query, body)
		var response struct {
			Servers []map[string]any `json:"servers"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Servers
	}
	all := "all_tenants=1"

	assert.Empty(t, list(member, ""))
	assert.Empty(t, list(member, "deleted=true"))
	assert.Empty(t, list(admin.TokenID, all+"&deleted=false&changes-since="+since))
	assert.Empty(t, list(member, "status=ACTIVE&changes-since="+since))
	for _, test := range []struct{ token, query string }{
		{admin.TokenID, all + "&deleted=true"},
		{admin.TokenID, all + "&status=DELETED&sort_key=terminated_at"},
		{admin.TokenID, all + "&changes-since=" + since},
		{member, "changes-since=" + since},
		{member, "changes-since=" + since + "&marker=" + fixtureServerID + "&limit=0"},
	} {
		listed := list(test.token, test.query)

		if test.query == "changes-since="+since+"&marker="+fixtureServerID+"&limit=0" {
			assert.Empty(t, listed)
			continue
		}
		require.Len(t, listed, 1, test.query)
		deleted := listed[0]
		assert.Equal(t, fixtureServerID, deleted["id"])
		assert.Equal(t, "DELETED", deleted["status"])
		assert.Equal(t, "deleted", deleted["OS-EXT-STS:vm_state"])
		assert.EqualValues(t, 0, deleted["OS-EXT-STS:power_state"])
		assert.NotNil(t, deleted["OS-SRV-USG:terminated_at"])
		assert.Equal(t, map[string]any{}, deleted["addresses"])
		assert.Equal(t, map[string]any{}, deleted["metadata"])
		assert.Equal(t, []any{}, deleted["os-extended-volumes:volumes_attached"])
		assert.NotContains(t, deleted, "security_groups")
		assert.NotContains(t, deleted, "progress")
	}

	status, headers, body := computeVersionCall(
		t, instance, admin.TokenID, "2.73", http.MethodGet, "/servers/"+fixtureServerID, "")
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
}
