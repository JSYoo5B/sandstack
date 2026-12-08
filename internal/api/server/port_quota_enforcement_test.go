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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func portQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/port-quota"
}

type portQuotaResources struct {
	client    *gophercloud.ServiceClient
	parent    *networks.Network
	subnet    *subnets.Subnet
	projectID string
}

func createPortQuotaResources(t *testing.T, provider *gophercloud.ProviderClient) portQuotaResources {
	t.Helper()
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "port quota parent"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.81.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	parent, err = networks.Get(t.Context(), client, parent.ID).Extract()
	require.NoError(t, err)
	return portQuotaResources{client: client, parent: parent, subnet: subnet, projectID: tokenProjectID(t, provider)}
}

func assertPortOverQuota(t *testing.T, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
		`"message":"Quota exceeded for resources: ['port'].","detail":""}}`, string(body))
}

// Controls are SandStack-specific; normal public port creation follows Neutron quota ordering.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudPortQuotaRecoveryPreservesAllocationsAndProjectIsolation(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	f, other := createPortQuotaResources(t, primary), createPortQuotaResources(t, secondary)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, portQuotaControlPath(f.projectID), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	baseline, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	require.Zero(t, baseline.Port.Used)
	control(http.MethodPut, `{"limit":1}`)
	_, err = ports.Create(t.Context(), f.client, ports.CreateOpts{
		NetworkID: f.parent.ID, FixedIPs: []ports.IP{{SubnetID: f.subnet.ID, IPAddress: "198.18.82.2"}},
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	afterIPFailure, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Zero(t, afterIPFailure.Port.Used)
	first, err := ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID, Name: "first"}).Extract()
	require.NoError(t, err)
	require.Equal(t, []ports.IP{{SubnetID: f.subnet.ID, IPAddress: "198.18.81.2"}}, first.FixedIPs)
	atCap, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, quotas.QuotaDetail{Limit: 1, Used: 1}, atCap.Port)
	for _, networkID := range []string{f.parent.ID, "00000000-0000-4000-8000-000000000000"} {
		status, headers, body := request(t, instance, http.MethodPost, portsPath,
			fmt.Sprintf(`{"port":{"network_id":%q,"name":"rejected"}}`, networkID),
			map[string]string{"X-Auth-Token": primary.Token()})
		assertPortOverQuota(t, status, headers, body)
	}
	_, err = ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID, Name: "SDK rejected"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	unchanged, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, atCap, unchanged)
	firstRead, err := ports.Get(t.Context(), f.client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, firstRead)
	parentRead, err := networks.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, f.parent, parentRead)
	pages, err := ports.List(f.client, ports.ListOpts{NetworkID: f.parent.ID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*first}, listed)
	foreign, err := ports.Create(t.Context(), other.client, ports.CreateOpts{NetworkID: other.parent.ID}).Extract()
	require.NoError(t, err)
	otherQuota, err := quotas.GetDetail(t.Context(), other.client, other.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, quotas.QuotaDetail{Limit: 500, Used: 1}, otherQuota.Port)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = f.client.Get(t.Context(), f.client.ServiceURL("quotas", f.projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, defaults.Quota.Port)
	require.NoError(t, ports.Delete(t.Context(), f.client, first.ID).ExtractErr())
	retry, err := ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID, Name: "retry"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, first.FixedIPs, retry.FixedIPs)
	control(http.MethodDelete, "")
	restored, err := ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID}).Extract()
	require.NoError(t, err)
	control(http.MethodPut, `{"limit":-1}`)
	unlimited, err := ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID}).Extract()
	require.NoError(t, err)
	current, err := quotas.Get(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.Port)
	for _, id := range []string{retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, ports.Delete(t.Context(), f.client, id).ExtractErr())
	}
	require.NoError(t, ports.Delete(t.Context(), other.client, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
}

// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L959-L967
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/plugins/utils.py#L334-L339
func TestGophercloudRouterInterfaceBypassesPublicPortQuotaButCountsUsage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	f := createPortQuotaResources(t, provider)
	router, err := routers.Create(t.Context(), f.client, routers.CreateOpts{Name: "internal quota bypass"}).Extract()
	require.NoError(t, err)
	baseline, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, portQuotaControlPath(f.projectID), `{"limit":0}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	added, err := routers.AddInterface(t.Context(), f.client, router.ID, routers.AddInterfaceOpts{SubnetID: f.subnet.ID}).Extract()
	require.NoError(t, err)
	port, err := ports.Get(t.Context(), f.client, added.PortID).Extract()
	require.NoError(t, err)
	assert.Equal(t, f.projectID, port.ProjectID)
	assert.Equal(t, router.ID, port.DeviceID)
	assert.Equal(t, "network:router_interface", port.DeviceOwner)
	assert.Equal(t, []ports.IP{{SubnetID: f.subnet.ID, IPAddress: f.subnet.GatewayIP}}, port.FixedIPs)
	usage, err := quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.Port = quotas.QuotaDetail{Limit: 0, Used: baseline.Port.Used + 1}
	assert.Equal(t, &expected, usage)
	status, _, body = request(t, instance, http.MethodPut, portQuotaControlPath(f.projectID), `{"limit":1}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	unchanged, err := ports.Get(t.Context(), f.client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, unchanged)
	_, err = routers.RemoveInterface(t.Context(), f.client, router.ID, routers.RemoveInterfaceOpts{SubnetID: f.subnet.ID}).Extract()
	require.NoError(t, err)
	created, err := ports.Create(t.Context(), f.client, ports.CreateOpts{NetworkID: f.parent.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{{SubnetID: f.subnet.ID, IPAddress: "198.18.81.2"}}, created.FixedIPs)
	require.NoError(t, ports.Delete(t.Context(), f.client, created.ID).ExtractErr())
	parentRead, err := networks.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, f.parent, parentRead)
	subnetRead, err := subnets.Get(t.Context(), f.client, f.subnet.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, f.subnet, subnetRead)
}

func TestPortQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := portQuotaControlPath(encodedID)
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
	capped.Port = 0
	for _, payload := range []string{
		`{}`, `{"limit":null}`, `{"limit":1.0}`, `{"limit":-2}`, `{"limit":2147483648}`,
		`{"limit":1,"limit":2}`, `{"limit":1}` + strings.Repeat(" ", 4096),
	} {
		status, _, body = request(t, instance, http.MethodPut, path, payload, admin)
		require.Equal(t, http.StatusBadRequest, status, "%q: %s", payload, body)
		assert.Equal(t, &capped, read())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, portQuotaControlPath("unknown-project"), "{", nil)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, portQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().Port)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
