package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/db_base_plugin_v2.py#L1821-L1855
func TestNeutronSubnetPoolRemovePrefixesScopeWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownerAuth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	adminAuth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	member := authenticateSecond(t, instance)
	memberAuth := map[string]string{"X-Auth-Token": member.Token()}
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
	poolID := create(adminAuth, "subnetpools", "subnetpool", fmt.Sprintf(
		`"name":"shared","project_id":%q,"shared":true,"prefixes":["10.20.0.0/16","10.30.0.0/16"]`,
		tokenProjectID(t, member)))
	networkID := create(ownerAuth, "networks", "network", `"name":"private"`)
	create(ownerAuth, "subnets", "subnet", fmt.Sprintf(
		`"network_id":%q,"ip_version":4,"subnetpool_id":%q,"cidr":"10.20.0.0/24"`, networkID, poolID))
	removeURL := networkPath + "/v2.0/subnetpools/" + poolID + "/remove_prefixes"
	body := `{"prefixes":["10.20.0.0/16"]}`

	adminStatus, _, adminBody := request(t, instance, http.MethodPut, removeURL, body, adminAuth)
	status, _, response := request(t, instance, http.MethodPut, removeURL, body, memberAuth)

	require.Equal(t, http.StatusBadRequest, adminStatus, "%s", adminBody)
	assertPortNeutronError(t, adminBody, "IllegalSubnetPoolPrefixUpdate")
	require.Equal(t, http.StatusOK, status, "%s", response)
	assert.JSONEq(t, `{"prefixes":["10.30.0.0/16"]}`, string(response))
}
