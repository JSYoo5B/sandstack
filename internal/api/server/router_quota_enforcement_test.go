package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func routerQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/router-quota"
}

// The override is a SandStack control; normal public router creation enforces quota.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L27-L45
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/availability_zone/router.py#L43-L66
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L311-L339
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudEnforcesControlledRouterQuotaPerProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID, otherProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Equal(t, quotas.QuotaDetail{Limit: 10}, baseline.Router)
	otherBaseline, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, routerQuotaControlPath(projectID), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	control(http.MethodPut, `{"limit":1}`)
	first, err := routers.Create(t.Context(), client, routers.CreateOpts{
		Name: "quota-first", Description: "preserved%2F+ router",
	}).Extract()
	require.NoError(t, err)
	assert.Empty(t, first.GatewayInfo.NetworkID)
	_, err = routers.Create(t.Context(), client, routers.CreateOpts{Name: "quota-rejected"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	control(http.MethodPut, `{"limit":0}`)
	// Both AZ validation and gateway-network lookup occur after quota in default Pecan.
	for _, payload := range []string{
		`{"router":{"name":"rejected"}}`,
		`{"router":{"name":"quota-before-zone","availability_zone_hints":["unknown-zone"]}}`,
		`{"router":{"name":"quota-before-gateway","external_gateway_info":{"network_id":"00000000-0000-4000-8000-000000000000"}}}`,
	} {
		status, headers, body := request(t, instance, http.MethodPost, routersPath, payload,
			map[string]string{"X-Auth-Token": primary.Token()})
		require.Equal(t, http.StatusConflict, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
			`"message":"Quota exceeded for resources: ['router'].","detail":""}}`, string(body))
	}
	read, err := routers.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	pages, err := routers.List(client, routers.ListOpts{ProjectID: projectID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := routers.ExtractRouters(pages)
	require.NoError(t, err)
	assert.Equal(t, []routers.Router{*first}, listed)
	atCap, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.Router = quotas.QuotaDetail{Limit: 0, Used: 1}
	assert.Equal(t, &expected, atCap)
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Zero(t, current.Router)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 10, defaults.Quota.Router)
	foreign, err := routers.Create(t.Context(), other, routers.CreateOpts{Name: "independent router"}).Extract()
	require.NoError(t, err)
	otherAfter, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.Router.Used++
	assert.Equal(t, &otherExpected, otherAfter)
	control(http.MethodPut, `{"limit":1}`)
	require.NoError(t, routers.Delete(t.Context(), client, first.ID).ExtractErr())
	retry, err := routers.Create(t.Context(), client, routers.CreateOpts{Name: "freed-slot"}).Extract()
	require.NoError(t, err)
	control(http.MethodDelete, "")
	restored, err := routers.Create(t.Context(), client, routers.CreateOpts{Name: "restored default"}).Extract()
	require.NoError(t, err)
	control(http.MethodPut, `{"limit":-1}`)
	unlimited, err := routers.Create(t.Context(), client, routers.CreateOpts{Name: "unlimited"}).Extract()
	require.NoError(t, err)
	current, err = quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.Router)
	for _, id := range []string{retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, routers.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, routers.Delete(t.Context(), other, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
}

func TestRouterQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := routerQuotaControlPath(encodedID)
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
	capped.Router = 0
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
		status, _, body = request(t, instance, method, routerQuotaControlPath("unknown-project"), "{", nil)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, routerQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().Router)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
