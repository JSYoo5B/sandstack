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

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1344-L1365
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3816-L3860
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/unit/db/main/test_api.py#L2110-L2132
func TestNovaDeletedServerHasNoFaultWire(t *testing.T) {
	for _, test := range []struct{ name, state string }{
		{"shown before the delete", "error"},
		{"recorded behind an active status", "active"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := newActionEventServer(t)
			server.act(t, `{"migrate":null}`)
			server.act(t, `{"os-resetState":{"state":"error"}}`)
			_, fault := server.shown(t, server.admin)
			require.NotNil(t, fault)
			server.act(t, `{"os-resetState":{"state":"`+test.state+`"}}`)
			require.NoError(t, servers.Delete(t.Context(), server.clients.compute, server.id).ExtractErr())

			status, _, body := computeCall(t, server.instance, issueAdminToken(t, server.instance, "").ID,
				http.MethodGet, "/servers/detail?all_tenants=1&deleted=true", "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			var listed struct {
				Servers []map[string]any `json:"servers"`
			}
			require.NoError(t, json.Unmarshal(body, &listed))
			require.Len(t, listed.Servers, 1)
			assert.Equal(t, server.id, listed.Servers[0]["id"])
			assert.Equal(t, "DELETED", listed.Servers[0]["status"])
			assert.NotContains(t, listed.Servers[0], "fault")
		})
	}
}
