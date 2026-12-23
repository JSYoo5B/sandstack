package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L598-L645
func TestDeletingANetworkWithAHiddenSubnetFails(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	adminNetwork := adminNetworkClient(t, instance.URL, admin)
	other := createGrantProject(t, instance, admin, "subnet-owner", "default")
	ctx := t.Context()
	owned, err := networks.Create(ctx, clients.network, networks.CreateOpts{Name: "owned"}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(ctx, adminNetwork, subnets.CreateOpts{
		NetworkID: owned.ID, CIDR: "192.0.2.0/24", IPVersion: gophercloud.IPv4, ProjectID: other,
	}).Extract()
	require.NoError(t, err)

	err = networks.Delete(ctx, clients.network, owned.ID).ExtractErr()

	var failure gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, 500, failure.Actual)
	assert.Contains(t, string(failure.Body), "Request Failed: internal server error while processing your request.")
	_, err = networks.Get(ctx, clients.network, owned.ID).Extract()
	require.NoError(t, err)
	require.NoError(t, networks.Delete(ctx, adminNetwork, owned.ID).ExtractErr())
}
