package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L69-L119
func TestNeutronListsRefuseUnknownFiltersAlikeWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, collection := range []string{
		"networks", "subnets", "ports", "routers", "floatingips", "security-groups", "security-group-rules",
		"address-scopes", "address-groups", "subnetpools", "rbac-policies", "trunks", "qos/policies",
	} {
		status, body := wire.call(http.MethodGet,
			"/network/v2.0/"+collection+"?zeta=1&changed_since=2000-01-01T00:00:00Z&zeta=2", "")

		assert.Equal(t, http.StatusBadRequest, status, collection)
		assert.JSONEq(t, neutronError("HTTPBadRequest", "['zeta', 'changed_since'] is invalid attribute for filtering"),
			string(body), collection)
	}
}

func TestNeutronFiltersSubnetsBySubnetPoolWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("pooled")["id"].(string)
	pool := wire.object(http.MethodPost, "/network/v2.0/subnetpools",
		`{"subnetpool":{"name":"p","prefixes":["10.64.0.0/16"]}}`, http.StatusCreated, "subnetpool")["id"].(string)
	wire.createSubnet(wire.createNetwork("plain")["id"].(string), "10.65.0.0/24")
	pooled := wire.object(http.MethodPost, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"subnetpool_id":"`+pool+`","prefixlen":24}}`,
		http.StatusCreated, "subnet")["id"]

	status, body := wire.call(http.MethodGet, subnetsPath+"?subnetpool_id="+pool, "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Subnets []struct{ ID string }
	}
	require.NoError(t, json.Unmarshal(body, &response))
	require.Len(t, response.Subnets, 1)
	assert.Equal(t, pooled, response.Subnets[0].ID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L189-L219
func TestNeutronListsTakeTheLastRepeatedPageParameterWire(t *testing.T) {
	wire := newNeutronWire(t)
	wire.createNetwork("a")
	wire.createNetwork("b")

	status, body := wire.call(http.MethodGet, networksPath+"?limit=bad&limit=1", "")
	badStatus, bad := wire.call(http.MethodGet, networksPath+"?limit=1&limit=bad", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Networks []any
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Len(t, response.Networks, 1)
	assert.Equal(t, http.StatusBadRequest, badStatus)
	assert.JSONEq(t, neutronError("BadRequest",
		"Bad limit request: Limit must be an integer 0 or greater and not 'bad'."), string(bad))
}
