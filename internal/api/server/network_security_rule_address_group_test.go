package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/addressgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L881-L911
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L181-L190
func TestGophercloudReferencesAddressGroupInSecurityGroupRule(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	addresses, err := addressgroups.Create(ctx, client, addressgroups.CreateOpts{Addresses: []string{}}).Extract()
	require.NoError(t, err)
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "peers"}).Extract()
	require.NoError(t, err)

	rule, err := rules.Create(ctx, client, rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		RemoteAddressGroupID: addresses.ID,
	}).Extract()
	require.NoError(t, err)
	pages, err := rules.List(client, rules.ListOpts{RemoteAddressGroupID: addresses.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	inUse := addressgroups.Delete(ctx, client, addresses.ID).ExtractErr()
	require.NoError(t, groups.Delete(ctx, client, group.ID).ExtractErr())
	released := addressgroups.Delete(ctx, client, addresses.ID).ExtractErr()

	assert.Equal(t, addresses.ID, rule.RemoteAddressGroupID)
	require.Len(t, listed, 1)
	assert.Equal(t, rule.ID, listed[0].ID)
	assert.True(t, gophercloud.ResponseCodeIs(inUse, http.StatusConflict), "%v", inUse)
	assert.NoError(t, released)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L881-L911
func TestSecurityGroupRuleAddressGroupRefusalsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance).Token()
	other := authenticateSecond(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	group := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"peers"}}`, owner)
	mine := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, owner)
	foreign := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, other)
	rule := func(remote string) string {
		return `{"security_group_rule":{"security_group_id":"` + group +
			`","direction":"ingress","ethertype":"IPv4",` + remote + `}}`
	}
	bulk := `{"security_group_rules":[{"security_group_id":"` + group +
		`","direction":"egress","ethertype":"IPv4","remote_address_group_id":"` + foreign + `"}]}`
	notFound := neutronError("AddressGroupNotFound", "Address group "+foreign+" could not be found.")

	foreignStatus, foreignBody := networkPolicySend(t, instance, http.MethodPost, securityGroupRulesPath,
		rule(`"remote_address_group_id":"`+foreign+`"`), owner)
	bulkStatus, bulkBody := networkPolicySend(t, instance, http.MethodPost, securityGroupRulesPath, bulk, owner)
	bothStatus, both := networkPolicySend(t, instance, http.MethodPost, securityGroupRulesPath,
		rule(`"remote_address_group_id":"`+mine+`","remote_ip_prefix":"10.0.0.0/24"`), owner)
	adminStatus, adminBody := networkPolicySend(t, instance, http.MethodPost, securityGroupRulesPath,
		rule(`"remote_address_group_id":"`+foreign+`"`), admin)
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete,
		addressGroupsPath+"/"+foreign, "", other)

	assert.Equal(t, http.StatusNotFound, foreignStatus)
	assert.JSONEq(t, notFound, string(foreignBody))
	assert.Equal(t, http.StatusNotFound, bulkStatus)
	assert.JSONEq(t, notFound, string(bulkBody))
	assert.Equal(t, http.StatusBadRequest, bothStatus)
	assert.JSONEq(t, neutronError("SecurityGroupMultipleRemoteEntites",
		"Only one of remote_ip_prefix or remote_group_id or remote_address_group_id may be provided."), string(both))
	assert.Equal(t, http.StatusCreated, adminStatus, "%s", adminBody)
	assert.Equal(t, http.StatusConflict, deleteStatus)
	assert.JSONEq(t, neutronError("AddressGroupInUse",
		"Address group "+foreign+" is in use on one or more security group rules."), string(deleted))
}
