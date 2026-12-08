package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func subnetQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/subnet-quota"
}

// The override URL is a SandStack control; enforcement uses normal Neutron CRUD.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudEnforcesControlledSubnetQuotaWithoutParentMutation(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "subnet quota parent"}).Extract()
	require.NoError(t, err)
	otherParent, err := networks.Create(t.Context(), other, networks.CreateOpts{Name: "other subnet quota parent"}).Extract()
	require.NoError(t, err)
	projectID, otherProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	dhcpDisabled := false
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Zero(t, baseline.Subnet.Used)
	otherBaseline, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, body string) {
		t.Helper()
		status, _, data := request(t, instance, method, subnetQuotaControlPath(projectID), body, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", data)
		assert.Empty(t, data)
	}
	create := func(cidr string) *subnets.Subnet {
		t.Helper()
		value, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
			NetworkID: parent.ID, CIDR: cidr, IPVersion: gophercloud.IPv4, EnableDHCP: &dhcpDisabled,
		}).Extract()
		require.NoError(t, err)
		return value
	}
	readParent := func() *networks.Network {
		t.Helper()
		value, err := networks.Get(t.Context(), client, parent.ID).Extract()
		require.NoError(t, err)
		return value
	}
	control(http.MethodPut, `{"limit":2}`)
	first := create("198.18.0.0/24")
	afterFirst := readParent()
	_, err = subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.0.128/25", IPVersion: gophercloud.IPv4, EnableDHCP: &dhcpDisabled,
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.Equal(t, afterFirst, readParent())
	afterOverlap, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.Subnet = quotas.QuotaDetail{Limit: 2, Used: 1}
	assert.Equal(t, &expected, afterOverlap)
	second := create("198.18.1.0/24")
	atCap := readParent()
	_, err = subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.2.0/24", IPVersion: gophercloud.IPv4, EnableDHCP: &dhcpDisabled,
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	// A syntactically valid absent network is resolved by the plugin after quota enforcement.
	// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L28-L40
	// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/api/v2/base.py#L712-L775
	for _, networkID := range []string{parent.ID, "00000000-0000-4000-8000-000000000000"} {
		status, headers, body := request(t, instance, http.MethodPost, subnetsPath,
			fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"198.18.2.0/24","ip_version":4,"enable_dhcp":false}}`, networkID),
			map[string]string{"X-Auth-Token": primary.Token()})
		require.Equal(t, http.StatusConflict, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
			`"message":"Quota exceeded for resources: ['subnet'].","detail":""}}`, string(body))
	}
	assert.Equal(t, atCap, readParent())
	atCapDetails, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected.Subnet.Used = 2
	assert.Equal(t, &expected, atCapDetails)
	firstRead, err := subnets.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, firstRead)
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, 2, current.Subnet)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 100, defaults.Quota.Subnet)
	foreign, err := subnets.Create(t.Context(), other, subnets.CreateOpts{
		NetworkID: otherParent.ID, CIDR: "198.19.0.0/24", IPVersion: gophercloud.IPv4, EnableDHCP: &dhcpDisabled,
	}).Extract()
	require.NoError(t, err)
	otherAfter, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.Subnet.Used++
	assert.Equal(t, &otherExpected, otherAfter)
	require.NoError(t, subnets.Delete(t.Context(), client, first.ID).ExtractErr())
	retry := create("198.18.2.0/24")
	control(http.MethodPut, `{"limit":0}`)
	beforeZero := readParent()
	_, err = subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.3.0/24", IPVersion: gophercloud.IPv4, EnableDHCP: &dhcpDisabled,
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	assert.Equal(t, beforeZero, readParent())
	control(http.MethodDelete, "")
	restored := create("198.18.3.0/24")
	control(http.MethodPut, `{"limit":-1}`)
	unlimited := create("198.18.4.0/24")
	current, err = quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.Subnet)
	for _, id := range []string{second.ID, retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, subnets.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, subnets.Delete(t.Context(), other, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
	assert.Empty(t, readParent().Subnets)
}

func TestSubnetQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	encoded := subnetQuotaControlPath(encodedID)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	baseline, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, encoded, `{"limit":0}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	capped := *baseline
	capped.Subnet = 0
	read := func() *quotas.Quota {
		t.Helper()
		value, err := quotas.Get(t.Context(), client, projectID).Extract()
		require.NoError(t, err)
		return value
	}
	assert.Equal(t, &capped, read())
	for _, payload := range []string{
		`{}`, `{"limit":null}`, `{"limit":1.0}`, `{"limit":-2}`, `{"limit":2147483648}`,
		`{"limit":1,"limit":2}`, `{"limit":1,"extra":0}`, `{"limit":1}` + strings.Repeat(" ", 4096),
	} {
		status, _, body = request(t, instance, http.MethodPut, encoded, payload, admin)
		require.Equal(t, http.StatusBadRequest, status, "%q: %s", payload, body)
		assert.Equal(t, &capped, read())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, subnetQuotaControlPath("unknown-project"), "{", nil)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, subnetQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, encoded, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().Subnet)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
