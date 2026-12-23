package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron's pecan hook validates a show query as it does a list query.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L76-L99
func TestNeutronShowQueryWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("show-query")["id"].(string)
	status, body := wire.call(http.MethodPost, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.93.0.0/24"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	paths := map[string]string{
		"network": networksPath + "/" + network,
		"subnet":  subnetsPath + "/" + responseID(t, body, "subnet"),
	}
	status, body = wire.call(http.MethodPost, portsPath, `{"port":{"network_id":"`+network+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	paths["port"] = portsPath + "/" + responseID(t, body, "port")

	for resource, path := range paths {
		status, plain := wire.call(http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", plain)
		for _, query := range []string{
			"name=other", "project_id=other", "name=", "marker=other", "page_reverse=maybe", "limit=1",
			"sort_key=name&sort_dir=desc",
		} {
			status, body := wire.call(http.MethodGet, path+"?"+query, "")

			require.Equal(t, http.StatusOK, status, "%s %s: %s", resource, query, body)
			assert.JSONEq(t, string(plain), string(body), "%s %s", resource, query)
		}
		for query, refusal := range map[string][2]string{
			"unknown=1&name=x": {"HTTPBadRequest", "['unknown'] is invalid attribute for filtering"},
			"limit=-1":         {"BadRequest", "Bad limit request: Limit must be an integer 0 or greater and not '-1'."},
			"sort_key=name":    {"HTTPBadRequest", "The number of sort_keys and sort_dirs must be same"},
		} {
			status, body := wire.call(http.MethodGet, path+"?"+query, "")

			assert.Equal(t, http.StatusBadRequest, status, "%s %s", resource, query)
			assert.JSONEq(t, `{"NeutronError":{"type":"`+refusal[0]+`","message":"`+refusal[1]+`","detail":""}}`,
				string(body), "%s %s", resource, query)
		}
	}
	for path, kind := range map[string]string{
		paths["network"] + "?admin_state_up=maybe":                           "InvalidInput",
		paths["network"] + "?mtu=large":                                      "InvalidInput",
		paths["subnet"] + "?ip_version=four":                                 "InvalidInput",
		paths["subnet"] + "?enable_dhcp=maybe":                               "InvalidInput",
		paths["port"] + "?fixed_ips=subnet":                                  "InvalidInput",
		networksPath + "/00000000-0000-0000-0000-000000000000?unknown=value": "HTTPBadRequest",
	} {
		status, body := wire.call(http.MethodGet, path, "")

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", path, body)
		assert.Contains(t, string(body), `"type":"`+kind+`"`, path)
	}
}

// Neither Neutron's pecan hook nor its extension deserializer reads the
// request's Content-Type.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L33-L49
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/wsgi.py#L51-L90
func TestNeutronIgnoresRequestContentTypeWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token(), "Content-Type": "text/plain"}

	for path, resource := range map[string]string{networksPath: "network", securityGroupsPath: "security_group"} {
		status, _, body := request(t, instance, http.MethodPost, path, `{"`+resource+`":{"name":"typed"}}`, auth)
		require.Equal(t, http.StatusCreated, status, "%s: %s", path, body)
		member := path + "/" + responseID(t, body, resource)

		status, _, body = request(t, instance, http.MethodPut, member, `{"`+resource+`":{"name":"retyped"}}`, auth)
		assert.Equal(t, http.StatusOK, status, "%s: %s", member, body)
		assert.Contains(t, string(body), `"name":"retyped"`)
	}
	status, _, body := request(t, instance, http.MethodPost, securityGroupsPath, `{`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "MalformedRequestBody")
}

func responseID(t *testing.T, body []byte, resource string) string {
	t.Helper()
	var response map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	require.NotEmpty(t, response[resource].ID)
	return response[resource].ID
}
