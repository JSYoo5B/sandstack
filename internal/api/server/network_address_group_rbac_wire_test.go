package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/addressgroups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L152-L263
func TestGophercloudSharesAddressGroup(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	region := gophercloud.EndpointOpts{Region: "RegionOne"}
	owner, err := openstack.NewNetworkV2(authenticate(t, instance), region)
	require.NoError(t, err)
	provider := authenticateSecond(t, instance)
	target, err := openstack.NewNetworkV2(provider, region)
	require.NoError(t, err)
	ctx := t.Context()
	group, err := addressgroups.Create(ctx, owner, addressgroups.CreateOpts{Addresses: []string{}}).Extract()
	require.NoError(t, err)

	policy, err := rbacpolicies.Create(ctx, owner, rbacpolicies.CreateOpts{
		ObjectType: "address_group", ObjectID: group.ID, Action: rbacpolicies.ActionAccessShared,
		TargetTenant: tokenProjectID(t, provider),
	}).Extract()
	require.NoError(t, err)
	shared, err := addressgroups.Get(ctx, target, group.ID).Extract()
	require.NoError(t, err)
	refused := addressgroups.Delete(ctx, target, group.ID).ExtractErr()
	require.NoError(t, rbacpolicies.Delete(ctx, owner, policy.ID).ExtractErr())
	_, hidden := addressgroups.Get(ctx, target, group.ID).Extract()

	assert.Equal(t, group.ID, shared.ID)
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusForbidden), "%v", refused)
	assert.True(t, gophercloud.ResponseCodeIs(hidden, http.StatusNotFound), "%v", hidden)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L152-L263
func TestAddressGroupSharingInUseWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	provider := authenticateSecond(t, instance)
	other := provider.Token()
	admin := issueAdminToken(t, instance, "").ID
	group := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, owner.Token())
	share := func(target, token string) string {
		return createPolicyNetworkResource(t, instance, rbacPoliciesPath,
			`{"rbac_policy":{"object_type":"address_group","object_id":"`+group+
				`","action":"access_as_shared","target_tenant":"`+target+`"}}`, token)
	}
	targeted := share(tokenProjectID(t, provider), owner.Token())
	securityGroup := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"peers"}}`, other)
	rule := createPolicyNetworkResource(t, instance, securityGroupRulesPath,
		`{"security_group_rule":{"security_group_id":"`+securityGroup+
			`","direction":"ingress","remote_address_group_id":"`+group+`","ethertype":"IPv4"}}`, other)

	blockedStatus, blocked := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+targeted, "", owner.Token())
	everyone := share("*", admin)
	coveredStatus, covered := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+targeted, "", owner.Token())
	wildcardStatus, wildcard := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+everyone, "", admin)
	ruleStatus, _ := networkPolicySend(t, instance, http.MethodDelete, securityGroupRulesPath+"/"+rule, "", other)
	releasedStatus, released := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+everyone, "", admin)

	inUse := func(target string) string {
		return neutronError("RbacPolicyInUse", "RBAC policy on object "+group+
			" cannot be removed because other objects depend on it.\nDetails: project_id="+target)
	}
	assert.Equal(t, http.StatusConflict, blockedStatus)
	assert.JSONEq(t, inUse(tokenProjectID(t, provider)), string(blocked))
	assert.Equal(t, http.StatusNoContent, coveredStatus, "%s", covered)
	assert.Equal(t, http.StatusConflict, wildcardStatus)
	assert.JSONEq(t, inUse("*"), string(wildcard))
	assert.Equal(t, http.StatusNoContent, ruleStatus)
	assert.Equal(t, http.StatusNoContent, releasedStatus, "%s", released)
}
