package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

func startOptionalServices(t *testing.T, change func(*server.Config)) *httptest.Server {
	t.Helper()
	config := testConfig("http://cloud.example")
	change(&config)
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

func enableEveryService(config *server.Config) {
	config.LoadBalancer, config.DNS, config.KeyManager = true, true, true
	config.Placement, config.BareMetal = true, true
}

func TestOptionalServicesAnswerTheSameAloneAndTogether(t *testing.T) {
	together := startOptionalServices(t, enableEveryService)
	togetherToken, _ := primaryComputeToken(t, together)
	for _, service := range []struct {
		path      string
		resources []string
		enable    func(*server.Config)
	}{
		{"/load-balancer", []string{"/v2.0/lbaas/loadbalancers", "/v2.0/lbaas/providers"},
			func(c *server.Config) { c.LoadBalancer = true }},
		{"/dns", []string{"/v2/zones", "/v2/limits"}, func(c *server.Config) { c.DNS = true }},
		{"/key-manager", []string{"/v1/secrets", "/v1/orders"}, func(c *server.Config) { c.KeyManager = true }},
		{"/baremetal", []string{"/v1", "/v1/nodes"}, func(c *server.Config) { c.BareMetal = true }},
		{"/placement", nil, func(c *server.Config) { c.Placement = true }},
	} {
		alone := startOptionalServices(t, service.enable)
		aloneToken, _ := primaryComputeToken(t, alone)
		for _, resource := range append([]string{"", "/"}, service.resources...) {
			for _, authenticated := range []bool{false, true} {
				aloneHeaders, togetherHeaders := map[string]string{}, map[string]string{}
				if authenticated {
					aloneHeaders["X-Auth-Token"], togetherHeaders["X-Auth-Token"] = aloneToken, togetherToken
				}

				wantStatus, _, want := request(
					t, alone, http.MethodGet, service.path+resource, "", aloneHeaders)
				status, _, body := request(
					t, together, http.MethodGet, service.path+resource, "", togetherHeaders)

				assert.Equal(t, wantStatus, status, "%s%s", service.path, resource)
				assert.Equal(t, string(want), string(body), "%s%s", service.path, resource)
			}
		}
	}
}

func TestResetDiscardsHeldWorkOfEveryOptionalService(t *testing.T) {
	instance := startOptionalServices(t, enableEveryService)
	caller := newLoadBalancerCaller(t, instance)
	for _, hold := range []string{
		"/load-balancer/hold-operations", "/dns/hold-changes", "/key-manager/hold-orders",
		"/bare-metal/hold-operations",
	} {
		status, _, body := request(t, instance, http.MethodPut, "/_sandstack"+hold, "", adminHeaders)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	zone := `{"name":"example.com.","email":"admin@example.com"}`
	order := `{"type":"key","meta":{"algorithm":"aes","bit_length":256,"mode":"cbc"}}`
	held := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	zoneHeld, _ := caller.send(t, http.MethodPost, dnsPath+"/zones", zone)
	orderHeld, _ := caller.send(t, http.MethodPost, keyManagerPath+"/orders", order)
	require.Equal(t, http.StatusAccepted, zoneHeld)
	require.Equal(t, http.StatusAccepted, orderHeld)
	system := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, `{"scope":"system"}`).ID}
	enrolled, node := system.send(t, http.MethodPost, bareMetalPath+"/nodes", `{"driver":"fake-hardware"}`)
	require.Equal(t, http.StatusCreated, enrolled)
	nodePath := "/nodes/" + node["uuid"].(string)
	nodeHeld, _ := system.send(
		t, http.MethodPut, bareMetalPath+nodePath+"/states/power", `{"target":"power on"}`)
	require.Equal(t, http.StatusAccepted, nodeHeld)

	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, http.StatusNotFound,
		loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+held+"/complete-operation"))
	status, _, body = request(
		t, instance, http.MethodPut, "/_sandstack/bare-metal"+nodePath+"/complete-operation", "", adminHeaders)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	system.token = issueAdminToken(t, instance, `{"scope":"system"}`).ID
	listedNodes, nodes := system.send(t, http.MethodGet, bareMetalPath+"/nodes", "")
	require.Equal(t, http.StatusOK, listedNodes)
	assert.Empty(t, nodes["nodes"])
	caller = newLoadBalancerCaller(t, instance)
	for path, collection := range map[string]string{
		loadBalancerPath + "/loadbalancers": "loadbalancers",
		dnsPath + "/zones":                  "zones",
		keyManagerPath + "/orders":          "orders",
	} {
		listed, answer := caller.send(t, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, listed)
		assert.Empty(t, answer[collection], path)
	}
	created := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	again, _ := caller.send(t, http.MethodPost, dnsPath+"/zones", zone)
	assert.Equal(t, "ACTIVE", caller.status(t, "loadbalancers", "loadbalancer", created))
	assert.Equal(t, http.StatusAccepted, again)
	_, zones := caller.send(t, http.MethodGet, dnsPath+"/zones", "")
	require.Len(t, zones["zones"], 1)
	assert.Equal(t, "ACTIVE", zones["zones"].([]any)[0].(map[string]any)["status"])
}
