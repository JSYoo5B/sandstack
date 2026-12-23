package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsecurity"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/extensions/port_security.py#L65-L81
func TestGophercloudNetworkOwnedPortHasNoPortSecurity(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	client.ProviderClient.SetToken(issueAdminToken(t, instance, "").ID)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{}).Extract()
	require.NoError(t, err)
	enabled := true
	var port struct {
		ports.Port
		portsecurity.PortSecurityExt
	}

	err = ports.Create(t.Context(), client, portsecurity.PortCreateOptsExt{
		CreateOptsBuilder:   ports.CreateOpts{NetworkID: network.ID, DeviceOwner: "network:dhcp"},
		PortSecurityEnabled: &enabled,
	}).ExtractInto(&port)

	require.NoError(t, err)
	assert.False(t, port.PortSecurityEnabled)
	assert.Empty(t, port.SecurityGroups)

	owner := "compute:nova"
	err = ports.Update(t.Context(), client, port.ID, ports.UpdateOpts{DeviceOwner: &owner}).ExtractInto(&port)
	require.NoError(t, err)
	assert.False(t, port.PortSecurityEnabled)

	for _, test := range []struct {
		attributes, kind string
		status           int
	}{
		{`"security_groups":["00000000-0000-0000-0000-000000000000"]`, "PortSecurityAndIPRequiredForSecurityGroups", http.StatusBadRequest},
		{`"allowed_address_pairs":[{"ip_address":"10.0.0.9"}]`, "AddressPairAndPortSecurityRequired",
			http.StatusConflict},
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/ports",
			`{"port":{"network_id":"`+network.ID+`","device_owner":"network:dhcp",`+test.attributes+`}}`,
			client.Token())

		assert.Equal(t, test.status, status, "%s", body)
		assert.Contains(t, string(body), test.kind)
	}
}
