package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Narrow the existing external subnet through its actual owner's SDK client.
// The pool error is independent of the default floating-IP quota of fifty.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/ipam_pluggable_backend.py#L114-L148
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L419-L425
func TestFloatingIPPoolExhaustionUsesNativeMessage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	adminIdentity := domainAdminClient(t, instance, false)
	adminProject, err := tokens.Get(t.Context(), adminIdentity, adminIdentity.TokenID).ExtractProject()
	require.NoError(t, err)
	externalBefore, err := subnets.Get(t.Context(), client, externalSubnetID).Extract()
	require.NoError(t, err)
	require.Equal(t, externalBefore.ProjectID, adminProject.ID)
	admin := *adminIdentity
	admin.Endpoint = instance.URL + networkPath + "/v2.0/"
	external, err := subnets.Update(t.Context(), &admin, externalSubnetID, subnets.UpdateOpts{
		AllocationPools: []subnets.AllocationPool{{Start: "203.0.113.2", End: "203.0.113.2"}},
	}).Extract()
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	before, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	first, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "203.0.113.2", first.FloatingIP)
	status, headers, body := request(t, instance, http.MethodPost, floatingIPsPath,
		fmt.Sprintf(`{"floatingip":{"floating_network_id":%q}}`, externalNetworkID),
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"IpAddressGenerationFailure",`+
		`"message":%q,"detail":""}}`, "No more IP addresses available on network "+externalNetworkID+"."), string(body))
	after, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *before
	expected.FloatingIP.Used++
	assert.Equal(t, &expected, after)
	read, err := floatingips.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	externalRead, err := subnets.Get(t.Context(), client, externalSubnetID).Extract()
	require.NoError(t, err)
	assert.Equal(t, external, externalRead)
	require.NoError(t, floatingips.Delete(t.Context(), client, first.ID).ExtractErr())
	retry, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, first.FloatingIP, retry.FloatingIP)
	require.NoError(t, floatingips.Delete(t.Context(), client, retry.ID).ExtractErr())
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, final)
}

func floatingIPQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/floatingip-quota"
}

// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudEnforcesFloatingIPQuotaWithoutChargingInternalPorts(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID, otherProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Equal(t, quotas.QuotaDetail{Limit: 50}, baseline.FloatingIP)
	otherBaseline, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, floatingIPQuotaControlPath(projectID), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	create := func() *floatingips.FloatingIP {
		t.Helper()
		value, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
			FloatingNetworkID: externalNetworkID,
		}).Extract()
		require.NoError(t, err)
		return value
	}
	control(http.MethodPut, `{"limit":1}`)
	first := create()
	assert.Equal(t, "DOWN", first.Status)
	assert.Empty(t, first.PortID)
	assert.Empty(t, first.FixedIP)
	assert.Empty(t, first.RouterID)
	status, _, body := request(t, instance, http.MethodGet, floatingIPsPath+"/"+first.ID, "",
		map[string]string{"X-Auth-Token": primary.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		FloatingIP map[string]any `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	for _, key := range []string{"port_id", "fixed_ip_address", "router_id"} {
		assert.Contains(t, shown.FloatingIP, key)
		assert.Nil(t, shown.FloatingIP[key])
	}
	_, err = floatingips.Create(t.Context(), client, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	control(http.MethodPut, `{"limit":0}`)
	for _, networkID := range []string{externalNetworkID, "00000000-0000-4000-8000-000000000000"} {
		status, headers, body := request(t, instance, http.MethodPost, floatingIPsPath,
			fmt.Sprintf(`{"floatingip":{"floating_network_id":%q}}`, networkID),
			map[string]string{"X-Auth-Token": primary.Token()})
		require.Equal(t, http.StatusConflict, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
			`"message":"Quota exceeded for resources: ['floatingip'].","detail":""}}`, string(body))
	}
	read, err := floatingips.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	pages, err := floatingips.List(client, floatingips.ListOpts{ProjectID: projectID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)
	assert.Equal(t, []floatingips.FloatingIP{*first}, listed)
	atCap, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.FloatingIP = quotas.QuotaDetail{Limit: 0, Used: 1}
	assert.Equal(t, &expected, atCap)
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Zero(t, current.FloatingIP)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 50, defaults.Quota.FloatingIP)
	foreign, err := floatingips.Create(t.Context(), other, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID}).Extract()
	require.NoError(t, err)
	otherAfter, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.FloatingIP.Used++
	assert.Equal(t, &otherExpected, otherAfter)
	control(http.MethodPut, `{"limit":1}`)
	require.NoError(t, floatingips.Delete(t.Context(), client, first.ID).ExtractErr())
	retry := create()
	assert.Equal(t, first.FloatingIP, retry.FloatingIP)
	control(http.MethodDelete, "")
	restored := create()
	control(http.MethodPut, `{"limit":-1}`)
	unlimited := create()
	current, err = quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.FloatingIP)
	for _, id := range []string{retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, floatingips.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, floatingips.Delete(t.Context(), other, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
}

func TestFloatingIPQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := floatingIPQuotaControlPath(encodedID)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	baseline, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	read := func() *quotas.Quota {
		t.Helper()
		value, err := quotas.Get(t.Context(), client, projectID).Extract()
		require.NoError(t, err)
		return value
	}
	status, _, body := request(t, instance, http.MethodPut, path, `{"limit":0}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	capped := *baseline
	capped.FloatingIP = 0
	assert.Equal(t, &capped, read())
	for _, payload := range []string{
		`{}`, `{"limit":null}`, `{"limit":1.0}`, `{"limit":-2}`, `{"limit":2147483648}`,
		`{"limit":1,"limit":2}`, `{"limit":1,"extra":0}`, `{"limit":1}` + strings.Repeat(" ", 4096),
	} {
		status, _, body = request(t, instance, http.MethodPut, path, payload, admin)
		require.Equal(t, http.StatusBadRequest, status, "%q: %s", payload, body)
		assert.Equal(t, &capped, read())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, actor := range []string{"", provider.Token()} {
			status, _, body = request(t, instance, method, floatingIPQuotaControlPath("unknown-project"), "{",
				map[string]string{"X-SandStack-Admin-Token": actor})
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, floatingIPQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().FloatingIP)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
