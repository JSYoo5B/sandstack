package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesRouterAndInterfaceWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	ctx := t.Context()
	escaped := fmt.Sprintf("%%%02x%s", resources.routerID[0], resources.routerID[1:])
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	baseline, err := routers.Get(ctx, resources.service, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, resources.routerID, baseline.ID)
	updated, err := routers.Update(ctx, resources.service, escaped, routers.UpdateOpts{Name: "literal%31-router"}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Name = "literal%31-router"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	added, err := routers.AddInterface(ctx, resources.service, escaped, routers.AddInterfaceOpts{SubnetID: resources.subnetID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.routerID, added.ID)
	assert.Equal(t, resources.subnetID, added.SubnetID)
	port, err := ports.Get(ctx, resources.service, added.PortID).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.routerID, port.DeviceID)
	assert.Equal(t, "network:router_interface", port.DeviceOwner)
	assert.Equal(t, []ports.IP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.1"}}, port.FixedIPs)
	err = routers.Delete(ctx, resources.service, escaped).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	unchanged, err := routers.Get(ctx, resources.service, resources.routerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(updated), withoutRevisionState(unchanged))
	removed, err := routers.RemoveInterface(ctx, resources.service, escaped, routers.RemoveInterfaceOpts{
		PortID: added.PortID, SubnetID: resources.subnetID,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, added, removed)
	_, err = ports.Get(ctx, resources.service, added.PortID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, routers.Delete(ctx, resources.service, escaped).ExtractErr())

	_, err = routers.Get(ctx, resources.service, resources.routerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = networks.Get(ctx, resources.service, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	parent, err := networks.Get(ctx, resources.service, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{resources.subnetID}, parent.Subnets)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L625-L686
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L745-L761
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L982-L1003
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L1212-L1235
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L65-L104
func TestNeutronRouterRoutesDecodeIDOnce(t *testing.T) {
	for _, operation := range []string{"get", "update", "delete", "add interface", "remove interface"} {
		t.Run(operation, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			resources := createRouterInterfaceResources(t, provider)
			escaped := fmt.Sprintf("%%%02x%s", resources.routerID[0], resources.routerID[1:])
			canonical := routersPath + "/" + resources.routerID
			encoded := routersPath + "/" + escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			method, suffix, payload, code := http.MethodGet, "", "", http.StatusOK
			switch operation {
			case "update":
				method, payload = http.MethodPut, `{"router":{"name":"wire%31-router"}}`
			case "delete":
				method, code = http.MethodDelete, http.StatusNoContent
			case "add interface":
				method, suffix, payload = http.MethodPut, "/add_router_interface", fmt.Sprintf(`{"subnet_id":%q}`, resources.subnetID)
			case "remove interface":
				_, err := routers.AddInterface(t.Context(), resources.service, resources.routerID,
					routers.AddInterfaceOpts{SubnetID: resources.subnetID}).Extract()
				require.NoError(t, err)
				method, suffix, payload = http.MethodPut, "/remove_router_interface", fmt.Sprintf(`{"subnet_id":%q}`, resources.subnetID)
			}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token string
				status      int
			}{
				{encoded, "", http.StatusUnauthorized},
				{encoded, "invalid-token", http.StatusUnauthorized},
				{canonical, second.Token(), http.StatusNotFound},
				{encoded, second.Token(), http.StatusNotFound},
				{encoded, unscoped.Token(), http.StatusForbidden},
				{routersPath + "/%25" + escaped[1:], provider.Token(), http.StatusNotFound},
			} {
				status, _, body := request(t, instance, method, denied.path+suffix, payload,
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
			}
			if suffix != "" {
				for _, field := range []string{"subnet_id", "port_id"} {
					status, _, body := request(t, instance, method, encoded+suffix,
						fmt.Sprintf(`{%q:%q}`, field, "%64"+resources.subnetID[1:]), auth)
					require.Equal(t, http.StatusBadRequest, status, "%s", body)
				}
			}
			if operation == "update" {
				status, _, body := request(t, instance, method, encoded,
					fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, "%36"+externalNetworkID[1:]), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			if operation == "delete" {
				status, _, body := request(t, instance, method, encoded, `{}`, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)

			status, headers, body := request(t, instance, method, encoded+suffix, payload, auth)

			require.Equal(t, code, status, "%s", body)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if operation == "delete" {
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assertPortNeutronError(t, body, "RouterNotFound")
				return
			}
			requireJSON(t, headers)
			if operation == "get" {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			if operation == "update" {
				var response struct {
					Router routers.Router `json:"router"`
				}
				require.NoError(t, json.Unmarshal(body, &response))
				assert.Equal(t, resources.routerID, response.Router.ID)
				assert.Equal(t, "wire%31-router", response.Router.Name)
				return
			}
			var response struct {
				PortID string `json:"port_id"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotEmpty(t, response.PortID)
			assert.JSONEq(t, fmt.Sprintf(`{"id":%q,"port_id":%q,"network_id":%q,"subnet_id":%q,"subnet_ids":[%q],"project_id":%q}`,
				resources.routerID, response.PortID, resources.networkID, resources.subnetID, resources.subnetID,
				tokenProjectID(t, provider)), string(body))
		})
	}
}
