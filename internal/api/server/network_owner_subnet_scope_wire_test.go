package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/db/model_query.py#L134-L170
func TestNeutronNetworkOwnerSubnetScopeWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownerAuth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	adminAuth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	member := authenticateSecond(t, instance)
	memberProject := tokenProjectID(t, member)
	create := func(auth map[string]string, path, resource, fields string) string {
		status, _, body := request(t, instance, http.MethodPost, networkPath+"/v2.0/"+path,
			fmt.Sprintf(`{%q:{%s}}`, resource, fields), auth)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var response map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response[resource].ID
	}
	networkID := create(ownerAuth, "networks", "network", `"name":"owned"`)
	own := create(ownerAuth, "subnets", "subnet", fmt.Sprintf(
		`"network_id":%q,"ip_version":4,"cidr":"192.0.2.0/24"`, networkID))
	foreign := create(adminAuth, "subnets", "subnet", fmt.Sprintf(
		`"network_id":%q,"project_id":%q,"ip_version":4,"cidr":"198.51.100.0/24"`, networkID, memberProject))
	router := create(ownerAuth, "routers", "router", `"name":"owned"`)
	adminPort := create(adminAuth, "ports", "port", fmt.Sprintf(
		`"network_id":%q,"fixed_ips":[{"subnet_id":%q}]`, networkID, foreign))
	networkURL := networkPath + "/v2.0/networks/" + networkID
	interfaceURL := routersPath + "/" + router + "/add_router_interface"

	for _, test := range []struct{ method, path, body, kind string }{
		{http.MethodPut, interfaceURL, fmt.Sprintf(`{"subnet_id":%q}`, foreign), "SubnetNotFound"},
		{
			http.MethodPost, networkPath + "/v2.0/ports",
			fmt.Sprintf(`{"port":{"network_id":%q,"fixed_ips":[{"subnet_id":%q}]}}`, networkID, foreign),
			"SubnetNotFound",
		},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, ownerAuth)

		require.Equal(t, http.StatusNotFound, status, "%s", body)
		assertPortNeutronError(t, body, test.kind)
	}

	status, _, body := request(t, instance, http.MethodPost, networkPath+"/v2.0/ports",
		fmt.Sprintf(`{"port":{"network_id":%q,"fixed_ips":[{"ip_address":"198.51.100.9"}]}}`, networkID), ownerAuth)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assertPortNeutronError(t, body, "InvalidIpForNetwork")

	status, _, body = request(t, instance, http.MethodPost, networkPath+"/v2.0/ports",
		fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID), ownerAuth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), own)
	assert.NotContains(t, string(body), foreign)
	var created struct {
		Port struct {
			ID string `json:"id"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &created))

	portURL := networkPath + "/v2.0/ports/" + created.Port.ID
	for _, test := range []struct {
		fixed, kind string
		status      int
	}{
		{fmt.Sprintf(`{"subnet_id":%q}`, foreign), "SubnetNotFound", http.StatusNotFound},
		{
			fmt.Sprintf(`{"subnet_id":%q,"ip_address":"198.51.100.9"}`, foreign),
			"SubnetNotFound", http.StatusNotFound,
		},
		{`{"ip_address":"198.51.100.9"}`, "InvalidIpForNetwork", http.StatusBadRequest},
	} {
		status, _, body = request(t, instance, http.MethodPut, portURL,
			fmt.Sprintf(`{"port":{"fixed_ips":[%s]}}`, test.fixed), ownerAuth)

		require.Equal(t, test.status, status, "%s", body)
		assertPortNeutronError(t, body, test.kind)
	}
	both := fmt.Sprintf(`{"port":{"fixed_ips":[{"subnet_id":%q},{"subnet_id":%q}]}}`, foreign, own)
	for _, auth := range []map[string]string{adminAuth, ownerAuth} {
		status, _, body = request(t, instance, http.MethodPut, portURL, both, auth)

		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body), foreign)
		assert.Contains(t, string(body), own)
	}

	status, _, body = request(t, instance, http.MethodDelete, networkURL, "", ownerAuth)
	require.Equal(t, http.StatusConflict, status, "%s", body)
	assertPortNeutronError(t, body, "NetworkInUse")
	for _, portID := range []string{adminPort, created.Port.ID} {
		status, _, body = request(t, instance, http.MethodDelete, networkPath+"/v2.0/ports/"+portID, "", adminAuth)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	status, _, body = request(t, instance, http.MethodDelete, networkURL, "", ownerAuth)
	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assertPortNeutronError(t, body, "HTTPInternalServerError")
	status, _, body = request(t, instance, http.MethodGet, networkURL, "", adminAuth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), foreign)
	assert.NotContains(t, string(body), own)

	status, _, body = request(t, instance, http.MethodDelete, networkURL, "", adminAuth)
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
}
