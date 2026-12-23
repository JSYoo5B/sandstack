package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1299-L1335
func TestSubnetPoolScopeChangeCountsVisibleSubnetsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := imagePolicyToken(t, instance, createGrantProject(t, instance, admin, "scope-owner", "default"), "member")
	tenant := tokenProjectID(t, authenticate(t, instance))
	create := func(token, path, resource, fields string) string {
		return createPolicyNetworkResource(t, instance, "/network/v2.0/"+path,
			fmt.Sprintf(`{%q:{%s}}`, resource, fields), token)
	}
	scope := func(name string) string {
		return create(owner, "address-scopes", "address_scope", fmt.Sprintf(`"name":%q,"ip_version":4`, name))
	}
	first, second := scope("first"), scope("second")
	pool := func(prefix string) string {
		return create(owner, "subnetpools", "subnetpool",
			fmt.Sprintf(`"name":%q,"prefixes":[%q],"address_scope_id":%q`, prefix, prefix, first))
	}
	moved, kept := pool("10.40.0.0/16"), pool("10.50.0.0/16")
	network := create(admin, "networks", "network", fmt.Sprintf(`"name":"private","project_id":%q`, tenant))
	for _, id := range []string{moved, kept} {
		create(admin, "subnets", "subnet", fmt.Sprintf(
			`"network_id":%q,"ip_version":4,"subnetpool_id":%q,"prefixlen":24,"project_id":%q`, network, id, tenant))
	}
	path := "/network/v2.0/subnetpools/" + moved
	body := fmt.Sprintf(`{"subnetpool":{"address_scope_id":%q}}`, second)

	adminStatus, refused := networkPolicySend(t, instance, http.MethodPut, path, body, admin)
	ownerStatus, updated := networkPolicySend(t, instance, http.MethodPut, path, body, owner)

	require.Equal(t, http.StatusBadRequest, adminStatus, "%s", refused)
	assert.Contains(t, string(refused), "NetworkAddressScopeAffinityError")
	require.Equal(t, http.StatusOK, ownerStatus, "%s", updated)
	assert.Contains(t, string(updated), second)
}
