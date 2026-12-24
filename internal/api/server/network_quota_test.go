package server_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const quotasPath = networkPath + "/v2.0/quotas"

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/quotasv2.py#L121-L124
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/quotasv2_detail.py#L54-L62
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/quota/driver_nolock.py#L96-L98
func TestGophercloudReadsNeutronQuotaUsagePerProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryClient, err := openstack.NewNetworkV2(primary, endpoint)
	require.NoError(t, err)
	secondClient, err := openstack.NewNetworkV2(second, endpoint)
	require.NoError(t, err)
	primaryProject := routerProjectID(t, primary)
	secondProject := routerProjectID(t, second)
	ctx := t.Context()
	before, err := quotas.GetDetail(ctx, primaryClient, primaryProject).Extract()
	require.NoError(t, err)

	network, err := networks.Create(ctx, primaryClient, networks.CreateOpts{Name: "quota"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(ctx, primaryClient, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "192.0.2.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	_, err = ports.Create(ctx, primaryClient, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{SubnetID: subnet.ID}},
	}).Extract()
	require.NoError(t, err)
	_, err = networks.Create(ctx, secondClient, networks.CreateOpts{Name: "second"}).Extract()
	require.NoError(t, err)
	after, err := quotas.GetDetail(ctx, primaryClient, primaryProject).Extract()
	require.NoError(t, err)
	limits, err := quotas.Get(ctx, primaryClient, primaryProject).Extract()
	require.NoError(t, err)
	secondDetail, err := quotas.GetDetail(ctx, secondClient, secondProject).Extract()
	require.NoError(t, err)
	_, crossDetailErr := quotas.GetDetail(ctx, primaryClient, secondProject).Extract()
	_, crossGetErr := quotas.Get(ctx, primaryClient, secondProject).Extract()

	assert.Equal(t, before.Network.Used+1, after.Network.Used)
	assert.Equal(t, before.Subnet.Used+1, after.Subnet.Used)
	assert.Equal(t, before.Port.Used+1, after.Port.Used)
	assert.Equal(t, before.SecurityGroup, after.SecurityGroup)
	assert.Equal(t, quotas.QuotaDetail{Limit: 100, Used: before.Network.Used + 1}, after.Network)
	assert.Equal(t, quotas.QuotaDetail{Limit: 500, Used: before.Port.Used + 1}, after.Port)
	assert.Equal(t, &quotas.Quota{
		FloatingIP: 50, Network: 100, Port: 500, RBACPolicy: 10, Router: 10,
		SecurityGroup: 10, SecurityGroupRule: 100, Subnet: 100, SubnetPool: -1, Trunk: -1,
	}, limits)
	assert.Equal(t, quotas.QuotaDetail{Limit: 100, Used: 1}, secondDetail.Network)
	assert.Equal(t, quotas.QuotaDetail{Limit: 100}, secondDetail.Subnet)
	assert.Equal(t, quotas.QuotaDetail{Limit: 500}, secondDetail.Port)
	assert.Equal(t, quotas.QuotaDetail{Limit: 10, Used: 1}, secondDetail.SecurityGroup)
	assert.Equal(t, quotas.QuotaDetail{Limit: 100, Used: 4}, secondDetail.SecurityGroupRule)
	assert.True(t, gophercloud.ResponseCodeIs(crossDetailErr, http.StatusForbidden), "%v", crossDetailErr)
	assert.True(t, gophercloud.ResponseCodeIs(crossGetErr, http.StatusForbidden), "%v", crossGetErr)
}

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/quotasv2.py#L51-L131
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/policies/quotas.py#L27-L83
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/quota.py#L31-L40
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/trunk.py#L26-L36
func TestNeutronQuotaWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryProject := routerProjectID(t, primary)
	secondProject := routerProjectID(t, second)
	auth := map[string]string{"X-Auth-Token": second.Token()}
	send := func(method, path, body string, want int) string {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, auth)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return string(data)
	}
	limits := `{"quota":{"network":100,"subnet":100,"subnetpool":-1,"port":500,"router":10,"router_route":30,
		"floatingip":50,"security_group":10,"security_group_rule":100,"rbac_policy":10,"trunk":-1}}`
	detail := func(limit int) string {
		return `{"limit":` + strconv.Itoa(limit) + `,"used":0,"reserved":0}`
	}
	details := `{"quota":{"network":` + detail(100) + `,"subnet":` + detail(100) +
		`,"subnetpool":` + detail(-1) + `,"port":` + detail(500) + `,"router":` + detail(10) + `,"router_route":` + detail(30) +
		`,"floatingip":` + detail(50) + `,"security_group":` + detail(10) +
		`,"security_group_rule":` + detail(100) + `,"rbac_policy":` + detail(10) + `,"trunk":` + detail(-1) + `}}`
	refusal := func(kind, message string) string {
		return `{"NeutronError":{"type":"` + kind + `","message":"` + message + `","detail":""}}`
	}
	ownPath := quotasPath + "/" + secondProject
	otherPath := quotasPath + "/" + primaryProject

	shown := send(http.MethodGet, ownPath, "", http.StatusOK)
	defaults := send(http.MethodGet, ownPath+"/default", "", http.StatusOK)
	detailed := send(http.MethodGet, ownPath+"/details", "", http.StatusOK)
	detailedJSON := send(http.MethodGet, ownPath+"/details.json", "", http.StatusOK)
	listed := send(http.MethodGet, quotasPath, "", http.StatusForbidden)
	otherShown := send(http.MethodGet, otherPath, "", http.StatusForbidden)
	otherDefaults := send(http.MethodGet, otherPath+"/default", "", http.StatusForbidden)
	otherDetailed := send(http.MethodGet, otherPath+"/details.json", "", http.StatusForbidden)
	updated := send(http.MethodPut, ownPath, `{"quota":{"network":1}}`, http.StatusForbidden)
	deleted := send(http.MethodDelete, ownPath, "", http.StatusForbidden)
	queried := send(http.MethodGet, ownPath+"?fields=network&unknown=1", "", http.StatusOK)

	getQuota := refusal("PolicyNotAuthorized", "rule:get_quota is disallowed by policy")
	assert.JSONEq(t, limits, shown)
	assert.JSONEq(t, limits, defaults)
	assert.JSONEq(t, details, detailed)
	assert.JSONEq(t, details, detailedJSON)
	assert.JSONEq(t, getQuota, listed)
	assert.JSONEq(t, getQuota, otherShown)
	assert.JSONEq(t, getQuota, otherDefaults)
	assert.JSONEq(t, refusal("AdminRequired", "User does not have admin privileges: "+
		"Only admin is authorized to access quotas for another project."), otherDetailed)
	assert.JSONEq(t, refusal("PolicyNotAuthorized", "rule:update_quota is disallowed by policy"), updated)
	assert.JSONEq(t, refusal("PolicyNotAuthorized", "rule:delete_quota is disallowed by policy"), deleted)
	assert.JSONEq(t, limits, queried)
	assert.JSONEq(t, limits, send(http.MethodGet, ownPath, "", http.StatusOK))
}
