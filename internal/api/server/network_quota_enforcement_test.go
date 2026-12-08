package server_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/network-quota"
}

// These quota overrides are SandStack controls; normal Neutron quota writes
// remain outside the supported policy. Enforcement is observed through real SDK calls.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
// https://github.com/openstack/neutron-lib/blob/90bf6b00858d707d8b7f4c3064a11b13cc5fe4ff/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudEnforcesControlledNetworkQuotaPerProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, primary)
	otherProject := tokenProjectID(t, secondary)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Equal(t, 1, baseline.Network.Used)
	otherBaseline, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	require.Zero(t, otherBaseline.SecurityGroup.Used)
	require.Zero(t, otherBaseline.SecurityGroupRule.Used)
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, networkQuotaControlPath(projectID), payload,
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	control(http.MethodPut, `{"limit":2}`)
	created, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "quota-last-slot"}).Extract()
	require.NoError(t, err)
	_, err = networks.Create(t.Context(), client, networks.CreateOpts{Name: "quota-rejected"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	status, headers, body := request(t, instance, http.MethodPost, networksPath, `{"network":{"name":"also-rejected"}}`,
		map[string]string{"X-Auth-Token": primary.Token()})
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
		`"message":"Quota exceeded for resources: ['network'].","detail":""}}`, string(body))
	status, headers, body = request(t, instance, http.MethodPost, networksPath,
		`{"network":{"name":"quota-before-zone","availability_zone_hints":["missing-zone"]}}`,
		map[string]string{"X-Auth-Token": primary.Token()})
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
		`"message":"Quota exceeded for resources: ['network'].","detail":""}}`, string(body))
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, 2, current.Network)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 100, defaults.Quota.Network)
	atLimit, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.Network = quotas.QuotaDetail{Limit: 2, Used: 2}
	assert.Equal(t, &expected, atLimit)
	read, err := networks.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, read)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut, networkQuotaControlPath(otherProject), `{"limit":0}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = networks.Create(t.Context(), other, networks.CreateOpts{Name: "fresh-project-rejected"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	otherCapped, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	freshExpected := *otherBaseline
	freshExpected.Network.Limit = 0
	assert.Equal(t, &freshExpected, otherCapped)
	status, _, body = request(t, instance, http.MethodDelete, networkQuotaControlPath(otherProject), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	foreign, err := networks.Create(t.Context(), other, networks.CreateOpts{Name: "independent-project"}).Extract()
	require.NoError(t, err)
	otherAfter, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.Network.Used++
	otherExpected.SecurityGroup.Used = 1
	otherExpected.SecurityGroupRule.Used = 4
	assert.Equal(t, &otherExpected, otherAfter)
	require.NoError(t, networks.Delete(t.Context(), client, created.ID).ExtractErr())
	retry, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "freed-slot"}).Extract()
	require.NoError(t, err)
	control(http.MethodPut, `{"limit":0}`)
	_, err = networks.Create(t.Context(), client, networks.CreateOpts{Name: "zero-cap"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	control(http.MethodDelete, "")
	restored, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "restored-default"}).Extract()
	require.NoError(t, err)
	control(http.MethodPut, `{"limit":-1}`)
	unlimitedQuota, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, unlimitedQuota.Network)
	unlimited, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "unlimited"}).Extract()
	require.NoError(t, err)
	for _, id := range []string{retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, networks.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, networks.Delete(t.Context(), other, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
	status, _, body = request(t, instance, http.MethodPut, quotasPath+"/"+projectID,
		`{"quota":{"network":1}}`, map[string]string{"X-Auth-Token": primary.Token()})
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
}

func TestNetworkQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	canonical := networkQuotaControlPath(projectID)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	encoded := networkQuotaControlPath(encodedID)
	doubled := networkQuotaControlPath(strings.Replace(encodedID, "%", "%25", 1))
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	read := func() *quotas.Quota {
		t.Helper()
		value, err := quotas.Get(t.Context(), client, projectID).Extract()
		require.NoError(t, err)
		return value
	}
	baseline := read()
	status, _, body := request(t, instance, http.MethodPut, encoded, `{"limit":1}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	capped := *baseline
	capped.Network = 1
	assert.Equal(t, &capped, read())
	for _, payload := range []string{
		``, `{}`, `{"limit":null}`, `{"limit":true}`, `{"limit":"1"}`, `{"limit":1.5}`,
		`{"limit":-2}`, `{"limit":2147483648}`, `{"limit":1,"extra":0}`, `[]`, `{`,
		`{"limit":1,"limit":2}`, `{"Limit":1}`, `{"limit":1e0}`, `{"limit":1.0}`, `{"limit":1}{}`,
		`{"limit":1}` + strings.Repeat(" ", 4096),
	} {
		status, _, body := request(t, instance, http.MethodPut, canonical, payload, admin)
		require.Equal(t, http.StatusBadRequest, status, "%q: %s", payload, body)
		assert.Equal(t, &capped, read())
	}
	for _, path := range []string{networkQuotaControlPath("unknown-project"), doubled} {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			status, _, body := request(t, instance, method, path, `{"limit":0}`, admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	for _, token := range []string{"", "wrong-admin-token"} {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			status, _, body := request(t, instance, method, networkQuotaControlPath("unknown-project"), "{",
				map[string]string{"X-SandStack-Admin-Token": token})
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, instance.URL+canonical,
		strings.NewReader(`{"limit":0}`))
	require.NoError(t, err)
	req.Header.Add("X-SandStack-Admin-Token", adminToken)
	req.Header.Add("X-SandStack-Admin-Token", adminToken)
	response, err := instance.Client().Do(req)
	require.NoError(t, err)
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", data)
	assert.Equal(t, &capped, read())
	status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, encoded, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().Network)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
