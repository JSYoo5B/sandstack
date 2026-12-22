package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/addressscopes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnetpool.py#L106-L148
func TestGophercloudSharesAddressScopeAndSubnetPool(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	region := gophercloud.EndpointOpts{Region: "RegionOne"}
	owner, err := openstack.NewNetworkV2(authenticate(t, instance), region)
	require.NoError(t, err)
	provider := authenticateSecond(t, instance)
	target, err := openstack.NewNetworkV2(provider, region)
	require.NoError(t, err)
	ctx := t.Context()
	scope, err := addressscopes.Create(ctx, owner, addressscopes.CreateOpts{Name: "scope", IPVersion: 4}).Extract()
	require.NoError(t, err)
	pool, err := subnetpools.Create(ctx, owner, subnetpools.CreateOpts{
		Name: "pool", Prefixes: []string{"10.40.0.0/16"}, AddressScopeID: scope.ID,
	}).Extract()
	require.NoError(t, err)
	share := func(objectType, objectID string) {
		_, err := rbacpolicies.Create(ctx, owner, rbacpolicies.CreateOpts{
			ObjectType: objectType, ObjectID: objectID, Action: rbacpolicies.ActionAccessShared,
			TargetTenant: tokenProjectID(t, provider),
		}).Extract()
		require.NoError(t, err)
	}

	share("address_scope", scope.ID)
	share("subnetpool", pool.ID)
	sharedScope, err := addressscopes.Get(ctx, target, scope.ID).Extract()
	require.NoError(t, err)
	sharedPool, err := subnetpools.Get(ctx, target, pool.ID).Extract()
	require.NoError(t, err)
	ownedPool, err := subnetpools.Get(ctx, owner, pool.ID).Extract()
	require.NoError(t, err)

	assert.True(t, sharedScope.Shared)
	assert.True(t, sharedPool.Shared)
	assert.False(t, ownedPool.Shared)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L152-L263
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnetpool.py#L106-L148
func TestAddressScopeAndSubnetPoolSharingWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	provider := authenticateSecond(t, instance)
	other := provider.Token()
	otherProject := tokenProjectID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	scope := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"ip_version":4}}`, owner.Token())
	pool := createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"p","prefixes":["10.41.0.0/16"],"address_scope_id":"`+scope+`"}}`, owner.Token())
	policyBody := func(objectType, objectID string) string {
		return `{"rbac_policy":{"object_type":"` + objectType + `","object_id":"` + objectID +
			`","action":"access_as_shared","target_tenant":"` + otherProject + `"}}`
	}

	earlyStatus, early := networkPolicySend(t, instance, http.MethodPost,
		rbacPoliciesPath, policyBody("subnetpool", pool), owner.Token())
	scopePolicy := createPolicyNetworkResource(t, instance, rbacPoliciesPath,
		policyBody("address_scope", scope), owner.Token())
	poolPolicy := createPolicyNetworkResource(t, instance, rbacPoliciesPath,
		policyBody("subnetpool", pool), owner.Token())
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, other)
	subnet := createPolicyNetworkResource(t, instance, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"subnetpool_id":"`+pool+`","prefixlen":24}}`, other)
	poolStatus, poolInUse := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+poolPolicy, "", owner.Token())
	targetPool := createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"t","prefixes":["10.42.0.0/16"],"address_scope_id":"`+scope+`"}}`, other)
	scopeStatus, scopeInUse := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+scopePolicy, "", owner.Token())
	subnetStatus, _ := networkPolicySend(t, instance, http.MethodDelete, subnetsPath+"/"+subnet, "", other)
	releasedPoolStatus, releasedPool := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+poolPolicy, "", owner.Token())
	targetPoolStatus, _ := networkPolicySend(t, instance, http.MethodDelete, subnetPoolsPath+"/"+targetPool, "", other)
	releasedScopeStatus, releasedScope := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+scopePolicy, "", owner.Token())
	sharedStatus, sharedRefusal := networkPolicySend(t, instance, http.MethodPost, subnetPoolsPath,
		`{"subnetpool":{"name":"s","prefixes":["10.43.0.0/16"],"shared":true,"address_scope_id":"`+scope+`"}}`, admin)

	refusal := func(objectID string) string {
		return neutronError("InvalidInput", "Invalid input for operation: Failed to create RBAC policy on object "+
			objectID+" because target project doesn't have access to associated address scope...")
	}
	inUse := func(objectID string) string {
		return neutronError("RbacPolicyInUse", "RBAC policy on object "+objectID+
			" cannot be removed because other objects depend on it.\nDetails: project_id="+otherProject)
	}
	assert.Equal(t, http.StatusBadRequest, earlyStatus)
	assert.JSONEq(t, refusal(pool), string(early))
	assert.Equal(t, http.StatusConflict, poolStatus)
	assert.JSONEq(t, inUse(pool), string(poolInUse))
	assert.Equal(t, http.StatusConflict, scopeStatus)
	assert.JSONEq(t, inUse(scope), string(scopeInUse))
	assert.Equal(t, http.StatusNoContent, subnetStatus)
	assert.Equal(t, http.StatusNoContent, releasedPoolStatus, "%s", releasedPool)
	assert.Equal(t, http.StatusNoContent, targetPoolStatus)
	assert.Equal(t, http.StatusNoContent, releasedScopeStatus, "%s", releasedScope)
	assert.Equal(t, http.StatusBadRequest, sharedStatus)
	assert.Contains(t, string(sharedRefusal), "access to associated address scope")
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L325-L378
func TestSharedAddressScopeOwnsWildcardPolicyWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	other := authenticateSecond(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	scope := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"ip_version":4,"shared":true}}`, admin)
	createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"p","prefixes":["10.44.0.0/16"],"shared":true,"address_scope_id":"`+scope+`"}}`, admin)

	_, visible := networkPolicySend(t, instance, http.MethodGet,
		addressScopesPath+"/"+scope+"?fields=shared", "", other)
	_, listed := networkPolicySend(t, instance, http.MethodGet,
		rbacPoliciesPath+"?object_id="+scope+"&fields=target_tenant", "", admin)
	unshareStatus, _ := networkPolicySend(t, instance, http.MethodPut, addressScopesPath+"/"+scope,
		`{"address_scope":{"shared":false}}`, admin)
	_, policies := networkPolicySend(t, instance, http.MethodGet,
		rbacPoliciesPath+"?object_id="+scope+"&fields=id", "", admin)
	var found struct {
		Policies []struct{ ID string } `json:"rbac_policies"`
	}
	require.NoError(t, json.Unmarshal(policies, &found))
	require.Len(t, found.Policies, 1)
	removeStatus, _ := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+found.Policies[0].ID, "", admin)

	assert.JSONEq(t, `{"address_scope":{"shared":true}}`, string(visible))
	assert.JSONEq(t, `{"rbac_policies":[{"target_tenant":"*"}]}`, string(listed))
	assert.Equal(t, http.StatusBadRequest, unshareStatus)
	assert.Equal(t, http.StatusConflict, removeStatus)
}
