package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type proxyFloatingIP struct {
	ID         string  `json:"id"`
	IP         string  `json:"ip"`
	FixedIP    *string `json:"fixed_ip"`
	InstanceID *string `json:"instance_id"`
	Pool       string  `json:"pool"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L93-L345
func TestNovaFloatingIPProxyWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	call := func(token, version, method, path, body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, method, computePath+path, body,
			map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
	}
	fault := func(token, version, method, path, body string, status int, kind, message string) {
		t.Helper()
		got, headers, data := call(token, version, method, path, body)
		requireNovaFault(t, status, kind, got, headers, data)
		assert.JSONEq(t, fmt.Sprintf(`{%q:{"code":%d,"message":%q}}`, kind, status, message), string(data))
	}
	show := func(id string) proxyFloatingIP {
		t.Helper()
		status, _, data := call(token, "2.1", http.MethodGet, "/os-floating-ips/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body struct {
			FloatingIP proxyFloatingIP `json:"floating_ip"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		return body.FloatingIP
	}
	action := "/servers/" + fixtureServerID + "/action"

	status, _, data := call(reader, "2.1", http.MethodGet, "/os-floating-ip-pools", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"floating_ip_pools":[{"name":"public"}]}`, string(data))

	status, _, data = call(token, "2.35", http.MethodPost, "/os-floating-ips", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var created struct {
		FloatingIP proxyFloatingIP `json:"floating_ip"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	floating := created.FloatingIP
	assert.Equal(t, "public", floating.Pool)
	assert.Nil(t, floating.FixedIP)
	assert.Nil(t, floating.InstanceID)
	add := fmt.Sprintf(`{"addFloatingIp":{"address":%q}}`, floating.IP)
	remove := fmt.Sprintf(`{"removeFloatingIp":{"address":%q}}`, floating.IP)

	fault(token, "2.1", http.MethodPost, "/os-floating-ips", `{"pool":"missing"}`,
		404, "itemNotFound", "Floating IP pool not found.")
	fault(reader, "2.1", http.MethodGet, "/os-floating-ips/missing", "",
		404, "itemNotFound", "Floating IP not found for ID missing")
	fault(token, "2.36", http.MethodGet, "/os-floating-ips", "",
		404, "itemNotFound", "The resource could not be found.")
	fault(token, "2.44", http.MethodPost, action, add,
		404, "itemNotFound", "The resource could not be found.")
	fault(token, "2.1", http.MethodPost, action, `{"addFloatingIp":{"address":"nope"}}`, 400, "badRequest",
		"Invalid input for field/attribute address. Value: nope. 'nope' is not valid under any of the given schemas")
	fault(token, "2.1", http.MethodPost, action, add, 400, "badRequest", "Instance network is not ready yet")

	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	status, _, data = call(token, "2.1", http.MethodPost, "/servers/"+fixtureServerID+"/os-interface",
		fmt.Sprintf(`{"interfaceAttachment":{"net_id":%q}}`, resources.networkID))
	require.Equal(t, http.StatusOK, status, "%s", data)
	status, headers, data := call(token, "2.1", http.MethodPost, action, add)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, data)
	assert.Contains(t, string(data), "is not reachable from subnet "+resources.subnetID)
	connectExternalRouter(t, resources)

	fault(token, "2.1", http.MethodPost, action, `{"addFloatingIp":{"address":"198.51.100.200"}}`,
		404, "itemNotFound", "floating IP not found")
	fault(token, "2.1", http.MethodPost, action,
		fmt.Sprintf(`{"addFloatingIp":{"address":%q,"fixed_address":"192.0.2.250"}}`, floating.IP),
		400, "badRequest", "Specified fixed address not assigned to instance")
	fault(token, "2.1", http.MethodPost, action, remove, 403, "forbidden",
		"Policy doesn't allow os_compute_api:os-floating-ips:remove to be performed.")
	fault(computeRoleToken(t, instance, projectID, "admin"), "2.1", http.MethodPost, action, remove,
		409, "conflictingRequest",
		"Floating IP "+floating.IP+" is not associated with instance "+fixtureServerID+".")
	for _, path := range []string{"/os-floating-ips", action} {
		status, headers, data := call(reader, "2.1", http.MethodPost, path, add)
		requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, data)
	}

	status, _, data = call(token, "2.43", http.MethodPost, action, add)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	associated := show(floating.ID)
	require.NotNil(t, associated.InstanceID)
	assert.Equal(t, fixtureServerID, *associated.InstanceID)
	assert.NotNil(t, associated.FixedIP)

	status, _, data = call(token, "2.1", http.MethodPost, action, remove)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	assert.Nil(t, show(floating.ID).InstanceID)

	status, _, data = call(token, "2.1", http.MethodGet, "/os-floating-ips", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, string(data), floating.ID)

	status, _, data = call(token, "2.1", http.MethodPost, action, add)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	status, _, data = call(token, "2.1", http.MethodPost, action, `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	fault(token, "2.1", http.MethodPost, action, add, 400, "badRequest", "Unable to associate floating IP "+
		floating.IP+" to fixed IP "+*associated.FixedIP+" for instance "+fixtureServerID+
		". Error: Fixed IP not found for address "+*associated.FixedIP+".")
	status, _, data = call(token, "2.1", http.MethodPost, action, remove)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	status, _, data = call(token, "2.1", http.MethodDelete, "/os-floating-ips/"+floating.ID, "")
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	fault(token, "2.1", http.MethodGet, "/os-floating-ips/"+floating.ID, "",
		404, "itemNotFound", "Floating IP not found for ID "+floating.ID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/networks.py#L34-L97
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/tenant_networks.py#L40-L108
func TestNovaNetworkProxyWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	call := func(token, version, path string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodGet, computePath+path, "",
			map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
	}
	list := func(token, path string) []map[string]any {
		t.Helper()
		status, _, data := call(token, "2.35", path)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body struct {
			Networks []map[string]any `json:"networks"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		require.NotEmpty(t, body.Networks)
		return body.Networks
	}

	members := list(token, "/os-networks")
	admins := list(admin, "/os-networks")
	tenants := list(token, "/os-tenant-networks")

	assert.Len(t, members[0], 11)
	assert.Len(t, admins[0], 32)
	assert.Contains(t, admins[0], "project_id")
	assert.Nil(t, admins[0]["project_id"])
	assert.Len(t, tenants[0], 3)
	assert.Equal(t, "None", tenants[0]["cidr"])
	for _, path := range []string{"/os-networks", "/os-tenant-networks"} {
		id := members[0]["id"].(string)
		status, _, data := call(token, "2.1", path+"/"+id)
		require.Equal(t, http.StatusOK, status, "%s", data)
		assert.Contains(t, string(data), id)

		status, headers, data := call(token, "2.1", path+"/missing")
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, data)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Network not found"}}`, string(data))

		status, headers, data = call(token, "2.36", path)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, data)
	}
}

func connectExternalRouter(t *testing.T, resources routerInterfaceResources) {
	t.Helper()
	isExternal := true
	pages, err := networks.List(resources.service, external.ListOptsExt{
		ListOptsBuilder: networks.ListOpts{}, External: &isExternal,
	}).AllPages(t.Context())
	require.NoError(t, err)
	discovered, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, discovered, 1)
	_, err = routers.Update(t.Context(), resources.service, resources.routerID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{NetworkID: discovered[0].ID},
	}).Extract()
	require.NoError(t, err)
	_, err = routers.AddInterface(t.Context(), resources.service, resources.routerID, routers.AddInterfaceOpts{
		SubnetID: resources.subnetID,
	}).Extract()
	require.NoError(t, err)
}
