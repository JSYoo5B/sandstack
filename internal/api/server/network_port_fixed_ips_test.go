package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudPortsHoldSeveralFixedIPs(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	service := resources.service
	ctx := t.Context()
	other, err := subnets.Create(ctx, service, subnets.CreateOpts{
		NetworkID: resources.networkID, CIDR: "10.67.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	created, err := ports.Create(ctx, service, ports.CreateOpts{
		NetworkID: resources.networkID,
		FixedIPs: []ports.IP{
			{SubnetID: other.ID}, {IPAddress: "10.66.0.9"}, {SubnetID: resources.subnetID},
		},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{
		{SubnetID: resources.subnetID, IPAddress: "10.66.0.2"},
		{SubnetID: resources.subnetID, IPAddress: "10.66.0.9"},
		{SubnetID: other.ID, IPAddress: "10.67.0.2"},
	}, created.FixedIPs)

	updated, err := ports.Update(ctx, service, created.ID, ports.UpdateOpts{
		FixedIPs: []ports.IP{{IPAddress: "10.66.0.9"}, {SubnetID: other.ID}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{
		{SubnetID: resources.subnetID, IPAddress: "10.66.0.9"},
		{SubnetID: other.ID, IPAddress: "10.67.0.2"},
	}, updated.FixedIPs)

	pages, err := ports.List(service, ports.ListOpts{
		FixedIPs: []ports.FixedIPOpts{{IPAddress: "10.67.0.2"}, {SubnetID: resources.subnetID}},
	}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*updated}, listed)
	reused, err := ports.Create(ctx, service, ports.CreateOpts{
		NetworkID: resources.networkID, FixedIPs: []ports.IP{{IPAddress: "10.66.0.2"}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.2"}}, reused.FixedIPs)
}

func TestPortFixedIPListWireErrors(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreign := createRouterInterfaceResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	payload := func(fixedIPs string) string {
		return fmt.Sprintf(`{"port":{"network_id":%q,"fixed_ips":%s}}`, resources.networkID, fixedIPs)
	}
	const missing = "00000000-0000-4000-8000-000000000000"

	for _, rejected := range []struct {
		name     string
		fixedIPs string
		status   int
		body     string
	}{
		{
			"duplicate address", `[{"ip_address":"10.66.0.9"},{"subnet_id":"` + resources.subnetID + `","ip_address":"10.66.0.9"}]`,
			http.StatusBadRequest,
			neutronErrorBody("HTTPBadRequest", "Invalid input for fixed_ips. Reason: Duplicate IP address '10.66.0.9'."),
		},
		{
			"subnet on another network", fmt.Sprintf(`[{"ip_address":"10.66.0.9"},{"subnet_id":%q}]`, foreign.subnetID),
			http.StatusBadRequest,
			neutronErrorBody("InvalidInput", fmt.Sprintf(
				"Invalid input for operation: Failed to create port on network %s, "+
					"because fixed_ips included invalid subnet %s.", resources.networkID, foreign.subnetID)),
		},
		{
			"missing subnet", fmt.Sprintf(`[{"subnet_id":%q}]`, missing),
			http.StatusNotFound,
			neutronErrorBody("SubnetNotFound", "Subnet "+missing+" could not be found."),
		},
		{
			"no selector", fmt.Sprintf(`[{"subnet_id":%q},{}]`, resources.subnetID),
			http.StatusBadRequest,
			neutronErrorBody("InvalidInput", "Invalid input for operation: IP allocation requires subnet_id or ip_address."),
		},
	} {
		t.Run(rejected.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, portsPath, payload(rejected.fixedIPs), auth)

			require.Equal(t, rejected.status, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, rejected.body, string(body))
		})
	}

	// https://docs.openstack.org/api-ref/network/v2/#create-port
	status, _, body := request(t, instance, http.MethodPost, portsPath,
		payload(`[{"ip_address":"10.66.0.20"},{"ip_address":"10.66.0.3"}]`), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), fmt.Sprintf(
		`"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.20"},{"subnet_id":%q,"ip_address":"10.66.0.3"}]`,
		resources.subnetID, resources.subnetID))
}

func TestPortWithoutFixedIPsOnNetworkWithSeveralSubnetsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	other, err := subnets.Create(t.Context(), resources.service, subnets.CreateOpts{
		NetworkID: resources.networkID, CIDR: "10.67.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	expectedSubnet, expectedAddress := resources.subnetID, "10.66.0.2"
	if other.ID < resources.subnetID {
		expectedSubnet, expectedAddress = other.ID, "10.67.0.2"
	}

	// https://docs.openstack.org/api-ref/network/v2/#create-port
	status, headers, body := request(t, instance, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, resources.networkID), auth)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	assert.Contains(t, string(body),
		fmt.Sprintf(`"fixed_ips":[{"subnet_id":%q,"ip_address":%q}]`, expectedSubnet, expectedAddress))
}
