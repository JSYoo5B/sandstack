package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// queriedService is a list whose filter takes any text.
type queriedService struct {
	name, path, collection, filter string
	create, item                   string
	headers                        map[string]string
	systemScoped                   bool

	undecodableStatus  int
	undecodableMessage string
}

var queriedServices = []queriedService{
	{
		name: "compute", path: "/compute/v2.1/servers", collection: "servers", filter: "name",
		create: `{"server":{"name":%q,"flavorRef":"1","imageRef":"` + fixtureImageID + `","networks":"none"}}`,
		item:   "name", headers: map[string]string{"X-OpenStack-Nova-API-Version": "2.37"},
		undecodableStatus: http.StatusBadRequest, undecodableMessage: "Query string is not UTF-8 encoded",
	},
	{
		name: "network", path: networksPath, collection: "networks", filter: "name",
		create: `{"network":{"name":%q}}`, item: "name",
		undecodableStatus: http.StatusInternalServerError, undecodableMessage: "HTTPInternalServerError",
	},
	{
		name: "extension network", path: "/network/v2.0/address-groups", collection: "address_groups", filter: "name",
		create: `{"address_group":{"name":%q}}`, item: "name",
		undecodableStatus: http.StatusInternalServerError, undecodableMessage: "HTTPInternalServerError",
	},
	{
		name: "volume", path: "/volume/v3/volumes", collection: "volumes", filter: "name",
		create: `{"volume":{"name":%q,"size":1}}`, item: "name",
		undecodableStatus: http.StatusBadRequest, undecodableMessage: "could not be decoded by Cinder.",
	},
	{
		name: "image", path: imagesPath, collection: "images", filter: "name",
		create: `{"name":%q}`, item: "name",
		undecodableStatus: http.StatusBadRequest, undecodableMessage: "decode",
	},
	{
		name: "load balancer", path: loadBalancerPath + "/flavorprofiles", collection: "flavorprofiles", filter: "name",
		create: `{"flavorprofile":{"name":%q,"provider_name":"octavia","flavor_data":"{}"}}`, item: "name",
	},
	{
		name: "DNS", path: "/dns/v2/zones", collection: "zones", filter: "description",
		create: `{"zone":true}`, item: "description",
		undecodableStatus: http.StatusInternalServerError, undecodableMessage: `"type":"unknown"`,
	},
	{
		name: "key manager", path: keyManagerPath + "/secrets", collection: "secrets", filter: "name",
		create: `{"name":%q}`, item: "name",
	},
	{
		name: "bare metal", path: bareMetalPath + "/nodes", collection: "nodes", filter: "resource_class",
		create: `{"driver":"fake-hardware","resource_class":%q}`, item: "resource_class",
		headers: map[string]string{"X-OpenStack-Ironic-API-Version": "latest"}, systemScoped: true,
	},
	{
		name: "placement", path: "/placement/resource_providers", collection: "resource_providers", filter: "name",
		create: `{"name":%q}`, item: "name", undecodableStatus: http.StatusBadRequest,
		undecodableMessage: "'utf-8' codec can't decode byte 0x88 in position 0: invalid start byte",
	},
}

// WebOb keeps an escape that it cannot decode as text and separates parameters
// at ';', where net/url drops the parameter.
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/compat.py#L96-L122
func TestListsKeepFiltersOfMalformedQueriesWire(t *testing.T) {
	instance := startOptionalServices(t, enableEveryService)
	for _, service := range queriedServices {
		t.Run(service.name, func(t *testing.T) {
			headers := service.requestHeaders(t, instance)
			for i, value := range []string{"another", "my%name%"} {
				body := fmt.Sprintf(service.create, value)
				if service.name == "DNS" {
					body = fmt.Sprintf(`{"name":"zone%d.example.","email":"a@example.org","description":%q}`, i, value)
				}
				status, _, data := request(t, instance, http.MethodPost, service.path, body, headers)
				require.Less(t, status, http.StatusMultipleChoices, "%s", data)
			}

			for _, query := range []string{service.filter + "=%6dy%name%", ";" + service.filter + "=my%25name%25"} {
				status, _, data := request(t, instance, http.MethodGet, service.path+"?"+query, "", headers)

				require.Equal(t, http.StatusOK, status, "%s: %s", query, data)
				assert.Equal(t, []any{"my%name%"}, service.listed(t, instance, data, headers), query)
			}
		})
	}
}

func TestListsRefuseQueriesThatAreNotUTF8Wire(t *testing.T) {
	instance := startOptionalServices(t, enableEveryService)
	for _, service := range queriedServices {
		if service.undecodableStatus == 0 {
			continue
		}
		t.Run(service.name, func(t *testing.T) {
			headers := service.requestHeaders(t, instance)

			status, _, data := request(
				t, instance, http.MethodGet, service.path+"?"+service.filter+"=%88", "", headers)

			assert.Equal(t, service.undecodableStatus, status, "%s", data)
			assert.Contains(t, string(data), service.undecodableMessage)
		})
	}
}

// Nova separates only at '&' where it reads the query with urllib.
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/simple_tenant_usage.py#L250-L255
func TestComputeReadsMalformedQueriesPerRouteWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{
		"X-Auth-Token": issueAdminToken(t, instance, "").ID, "X-OpenStack-Nova-API-Version": "2.10",
	}
	status, _, data := request(
		t, instance, http.MethodPost, "/compute/v2.1/os-keypairs", `{"keypair":{"name":"own"}}`, headers)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	othersStatus, _, others := request(
		t, instance, http.MethodGet, "/compute/v2.1/os-keypairs?user_id=%my%", "", headers)
	usageStatus, _, usage := request(
		t, instance, http.MethodGet, "/compute/v2.1/os-simple-tenant-usage?start=2020-01-01;x", "", headers)

	require.Equal(t, http.StatusOK, othersStatus, "%s", others)
	assert.JSONEq(t, `{"keypairs":[]}`, string(others))
	assert.Equal(t, http.StatusBadRequest, usageStatus, "%s", usage)
}

func (s queriedService) requestHeaders(t *testing.T, instance *httptest.Server) map[string]string {
	t.Helper()
	scope := ""
	if s.systemScoped {
		scope = `{"scope":"system"}`
	}
	headers := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, scope).ID}
	for name, value := range s.headers {
		headers[name] = value
	}
	return headers
}

func (s queriedService) listed(
	t *testing.T, instance *httptest.Server, data []byte, headers map[string]string,
) []any {
	t.Helper()
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &body))
	var items []map[string]any
	require.NoError(t, json.Unmarshal(body[s.collection], &items), "%s", data)
	values := make([]any, len(items))
	for i, item := range items {
		if s.name == "bare metal" {
			// The short view leaves the resource class out.
			status, _, shown := request(
				t, instance, http.MethodGet, s.path+"/"+item["uuid"].(string), "", headers)
			require.Equal(t, http.StatusOK, status, "%s", shown)
			require.NoError(t, json.Unmarshal(shown, &item))
		}
		values[i] = item[s.item]
	}
	return values
}
