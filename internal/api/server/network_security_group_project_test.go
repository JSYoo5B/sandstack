package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L166-L199
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L1169-L1205
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L1239-L1250
func TestGophercloudCreatesDefaultSecurityGroupPerProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryClient, err := openstack.NewNetworkV2(primary, endpoint)
	require.NoError(t, err)
	secondClient, err := openstack.NewNetworkV2(second, endpoint)
	require.NoError(t, err)
	secondProject := routerProjectID(t, second)
	ctx := t.Context()
	listGroups := func(client *gophercloud.ServiceClient) []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, groups.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return listed
	}
	primaryGroups := listGroups(primaryClient)
	require.Len(t, primaryGroups, 1)

	secondGroups := listGroups(secondClient)
	network, err := networks.Create(ctx, secondClient, networks.CreateOpts{Name: "second"}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, secondClient, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)

	require.Len(t, secondGroups, 1)
	group := secondGroups[0]
	assert.NotEqual(t, primaryGroups[0].ID, group.ID)
	assert.Equal(t, "default", group.Name)
	assert.Equal(t, secondProject, group.ProjectID)
	assert.True(t, group.Stateful)
	require.Len(t, group.Rules, 4)
	directions := make(map[[2]string]string, len(group.Rules))
	for _, rule := range group.Rules {
		assert.Equal(t, group.ID, rule.SecGroupID)
		assert.Equal(t, secondProject, rule.ProjectID)
		directions[[2]string{rule.Direction, rule.EtherType}] = rule.RemoteGroupID
	}
	assert.Equal(t, map[[2]string]string{
		{"egress", "IPv4"}:  "",
		{"egress", "IPv6"}:  "",
		{"ingress", "IPv4"}: group.ID,
		{"ingress", "IPv6"}: group.ID,
	}, directions)
	assert.Equal(t, []string{group.ID}, port.SecurityGroups)
	assert.Equal(t, secondGroups, listGroups(secondClient))
	assert.Equal(t, primaryGroups, listGroups(primaryClient))
	_, crossReadErr := groups.Get(ctx, primaryClient, group.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(crossReadErr, http.StatusNotFound), "%v", crossReadErr)
}

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L89-L163
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L261-L272
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L1046-L1066
func TestNeutronDefaultSecurityGroupPerProjectWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	second := authenticateSecond(t, instance)
	secondProject := routerProjectID(t, second)
	auth := map[string]string{"X-Auth-Token": second.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	send := func(method, path, body string, headers map[string]string, want int) []byte {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, headers)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return data
	}
	var created struct {
		SecurityGroup struct {
			ID string `json:"id"`
		} `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"custom"}}`, auth, http.StatusCreated), &created))

	var rules struct {
		SecurityGroupRules []struct {
			SecurityGroupID    string  `json:"security_group_id"`
			RemoteGroupID      *string `json:"remote_group_id"`
			ProjectID          string  `json:"project_id"`
			BelongsToDefaultSG bool    `json:"belongs_to_default_sg"`
		} `json:"security_group_rules"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodGet, networkPath+"/v2.0/security-group-rules",
		"", auth, http.StatusOK), &rules))
	var listed struct {
		SecurityGroups []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			ProjectID string `json:"project_id"`
			TenantID  string `json:"tenant_id"`
		} `json:"security_groups"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodGet, securityGroupsPath+"?name=default",
		"", auth, http.StatusOK), &listed))

	require.Len(t, listed.SecurityGroups, 1)
	defaultGroup := listed.SecurityGroups[0]
	assert.Equal(t, "default", defaultGroup.Name)
	assert.Equal(t, secondProject, defaultGroup.ProjectID)
	assert.Equal(t, secondProject, defaultGroup.TenantID)
	assert.NotEqual(t, created.SecurityGroup.ID, defaultGroup.ID)
	require.Len(t, rules.SecurityGroupRules, 6)
	defaultRules := 0
	for _, rule := range rules.SecurityGroupRules {
		assert.Equal(t, secondProject, rule.ProjectID)
		assert.Equal(t, rule.SecurityGroupID == defaultGroup.ID, rule.BelongsToDefaultSG)
		if rule.RemoteGroupID != nil {
			assert.Equal(t, defaultGroup.ID, *rule.RemoteGroupID)
		}
		if rule.BelongsToDefaultSG {
			defaultRules++
		}
	}
	assert.Equal(t, 4, defaultRules)
	assertPortNeutronError(t, send(http.MethodDelete, securityGroupsPath+"/"+defaultGroup.ID,
		"", auth, http.StatusConflict), "SecurityGroupCannotRemoveDefault")

	send(http.MethodPost, "/_sandstack/reset", "", admin, http.StatusNoContent)
	createControlFixture(t, instance, secondFixtureBody)
	renewed := map[string]string{"X-Auth-Token": authenticateSecond(t, instance).Token()}
	send(http.MethodGet, securityGroupsPath+"/"+defaultGroup.ID, "", renewed, http.StatusNotFound)
}
