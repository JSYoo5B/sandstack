package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_fip_port_details.py#L33-L44
func TestFloatingIPDescribesPortOfAnotherProjectWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	admin := issueAdminToken(t, instance, "").ID

	id := createPolicyNetworkResource(t, instance, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"tenant_id":"other","floating_network_id":%q,"port_id":%q}}`,
		resources.externalNetworkID, resources.portID), admin)

	status, body := networkPolicySend(t, instance, http.MethodGet, floatingIPsPath+"/"+id, "", admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		FloatingIP struct {
			ProjectID   string `json:"project_id"`
			PortDetails *struct {
				NetworkID string `json:"network_id"`
			} `json:"port_details"`
		} `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	assert.Equal(t, "other", shown.FloatingIP.ProjectID)
	require.NotNil(t, shown.FloatingIP.PortDetails)
	assert.Equal(t, resources.networkID, shown.FloatingIP.PortDetails.NetworkID)
}

// Neutron raises this message without filling in the port ID.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1377-L1380
func TestFloatingIPRefusesDHCPPortWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	portID := createPolicyNetworkResource(t, instance, portsPath, fmt.Sprintf(
		`{"port":{"network_id":%q,"device_owner":"network:dhcp"}}`, resources.networkID), admin)

	status, body := networkPolicySend(t, instance, http.MethodPost, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"port_id":%q}}`, resources.externalNetworkID, portID), admin)

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, neutronError("BadRequest",
		"Bad floatingip request: Port %(id)s is unable to be assigned a floating IP."), string(body))
}
