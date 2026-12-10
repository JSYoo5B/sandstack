package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Decode the extension separately from SecGroup's custom JSON unmarshaler.
type SecurityGroupSharedExt struct {
	Shared bool `json:"shared"`
}

type securityGroupWithSharedState struct {
	groups.SecGroup
	SecurityGroupSharedExt
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/objects/securitygroup.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/objects/rbac_db.py
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/rbac_security_groups.py
func TestGophercloudSharesSecurityGroupWithPortInAnotherProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	owner, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	target, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ownerProject, targetProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	group, err := groups.Create(t.Context(), owner, groups.CreateOpts{
		Name: "shared ingress", Description: "owner%2F+ security group",
	}).Extract()
	require.NoError(t, err)
	ingress, err := rules.Create(t.Context(), owner, rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22, RemoteIPPrefix: "192.0.2.0/24",
	}).Extract()
	require.NoError(t, err)
	_, err = attributestags.ReplaceAll(t.Context(), owner, "security-groups", group.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"shared%2F+"}}).Extract()
	require.NoError(t, err)
	readGroup := func(client *gophercloud.ServiceClient) securityGroupWithSharedState {
		t.Helper()
		response := groups.Get(t.Context(), client, group.ID)
		base, err := response.Extract()
		require.NoError(t, err)
		var envelope struct {
			Group SecurityGroupSharedExt `json:"security_group"`
		}
		require.NoError(t, response.ExtractInto(&envelope))
		return securityGroupWithSharedState{SecGroup: *base, SecurityGroupSharedExt: envelope.Group}
	}
	listGroup := func(client *gophercloud.ServiceClient) []securityGroupWithSharedState {
		t.Helper()
		pages, err := groups.List(client, groups.ListOpts{ID: group.ID}).AllPages(t.Context())
		require.NoError(t, err)
		base, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		page := pages.(groups.SecGroupPage)
		var envelope struct {
			Groups []struct {
				ID     string `json:"id"`
				Shared bool   `json:"shared"`
			} `json:"security_groups"`
		}
		require.NoError(t, page.ExtractInto(&envelope))
		require.Len(t, envelope.Groups, len(base))
		sharedByID := make(map[string]bool, len(envelope.Groups))
		for _, state := range envelope.Groups {
			sharedByID[state.ID] = state.Shared
		}
		listed := make([]securityGroupWithSharedState, 0, len(base))
		for _, item := range base {
			shared, ok := sharedByID[item.ID]
			require.True(t, ok)
			listed = append(listed, securityGroupWithSharedState{
				SecGroup: item, SecurityGroupSharedExt: SecurityGroupSharedExt{Shared: shared},
			})
		}
		return listed
	}
	ownerBaseline := readGroup(owner)
	require.Len(t, ownerBaseline.Rules, 3)
	assert.False(t, ownerBaseline.Shared)
	parent, err := networks.Create(t.Context(), target, networks.CreateOpts{Name: "recipient private network"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), target, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.98.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	ownerQuota, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	targetQuota, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	_, err = groups.Get(t.Context(), target, group.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, listGroup(target))
	policy, err := rbacpolicies.Create(t.Context(), owner, rbacpolicies.CreateOpts{
		ObjectType: "security_group", ObjectID: group.ID,
		Action: rbacpolicies.ActionAccessShared, TargetTenant: targetProject,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "security_group", policy.ObjectType)
	assert.Equal(t, ownerProject, policy.ProjectID)
	assert.Equal(t, targetProject, policy.TargetTenant)
	shared := readGroup(target)
	assert.True(t, shared.Shared)
	assert.Equal(t, ownerBaseline.SecGroup, shared.SecGroup)
	assert.Equal(t, ownerBaseline, readGroup(owner), "sharing does not revise or copy the security group")
	listed := listGroup(target)
	require.Len(t, listed, 1)
	assert.True(t, listed[0].Shared)
	assert.Equal(t, ownerBaseline.SecGroup, listed[0].SecGroup)
	// Nested group rules are readable; standalone rule policy remains owner-only.
	_, err = rules.Get(t.Context(), target, ingress.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	rulePages, err := rules.List(target, rules.ListOpts{SecGroupID: group.ID}).AllPages(t.Context())
	require.NoError(t, err)
	standalone, err := rules.ExtractRules(rulePages)
	require.NoError(t, err)
	assert.Empty(t, standalone)
	boundGroups := []string{group.ID}
	port, err := ports.Create(t.Context(), target, ports.CreateOpts{
		NetworkID: parent.ID, Name: "recipient uses owner SG", Description: "preserved port metadata",
		FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: "198.18.98.2"}}, SecurityGroups: &boundGroups,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, targetProject, port.ProjectID)
	require.Empty(t, port.DeviceID, "an unbound port reference still prevents sharing revocation")
	assert.Equal(t, boundGroups, port.SecurityGroups)
	ownerAfter, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	expectedOwner := *ownerQuota
	expectedOwner.RBACPolicy.Used++
	assert.Equal(t, &expectedOwner, ownerAfter)
	targetAfter, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	expectedTarget := *targetQuota
	expectedTarget.Port.Used++
	assert.Equal(t, &expectedTarget, targetAfter, "shared groups and rules remain charged only to their owner")
	unchangedTarget, err := rbacpolicies.Update(t.Context(), owner, policy.ID,
		rbacpolicies.UpdateOpts{TargetTenant: targetProject}).Extract()
	require.NoError(t, err)
	assert.Equal(t, policy, unchangedTarget)
	assertInUse := func(err error) {
		t.Helper()
		require.Error(t, err)
		var response gophercloud.ErrUnexpectedResponseCode
		require.ErrorAs(t, err, &response)
		require.Equal(t, http.StatusConflict, response.Actual)
		requireJSON(t, response.ResponseHeader)
		var fault struct {
			Error struct {
				Type string `json:"type"`
			} `json:"NeutronError"`
		}
		require.NoError(t, json.Unmarshal(response.Body, &fault))
		assert.Equal(t, "RbacPolicyInUse", fault.Error.Type)
	}
	_, err = rbacpolicies.Update(t.Context(), owner, policy.ID,
		rbacpolicies.UpdateOpts{TargetTenant: ownerProject}).Extract()
	assertInUse(err)
	assertInUse(rbacpolicies.Delete(t.Context(), owner, policy.ID).ExtractErr())
	readPolicy, err := rbacpolicies.Get(t.Context(), owner, policy.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, policy, readPolicy)
	assert.Equal(t, ownerBaseline, readGroup(owner))
	assert.Equal(t, shared, readGroup(target))
	preservedPort, err := ports.Get(t.Context(), target, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, preservedPort)
	empty := []string{}
	detached, err := ports.Update(t.Context(), target, port.ID, ports.UpdateOpts{SecurityGroups: &empty}).Extract()
	require.NoError(t, err)
	assert.Empty(t, detached.SecurityGroups)
	assert.Greater(t, detached.RevisionNumber, port.RevisionNumber)
	assert.False(t, detached.UpdatedAt.Before(port.UpdatedAt))
	expectedDetached := *port
	expectedDetached.SecurityGroups = []string{}
	expectedDetached.RevisionNumber, expectedDetached.UpdatedAt = detached.RevisionNumber, detached.UpdatedAt
	assert.Equal(t, &expectedDetached, detached)
	require.NoError(t, rbacpolicies.Delete(t.Context(), owner, policy.ID).ExtractErr())
	_, err = groups.Get(t.Context(), target, group.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, listGroup(target))
	_, err = ports.Update(t.Context(), target, port.ID, ports.UpdateOpts{SecurityGroups: &boundGroups}).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	var failedRebind gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &failedRebind)
	assertPortNeutronError(t, failedRebind.Body, "SecurityGroupNotFound")
	afterFailedRebind, err := ports.Get(t.Context(), target, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, detached, afterFailedRebind)
	assert.Equal(t, ownerBaseline, readGroup(owner))
	finalOwnerQuota, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, ownerQuota, finalOwnerQuota)
	require.NoError(t, ports.Delete(t.Context(), target, port.ID).ExtractErr())
	finalTargetQuota, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, targetQuota, finalTargetQuota)
	require.NoError(t, groups.Delete(t.Context(), owner, group.ID).ExtractErr())
}
