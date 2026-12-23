package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L125-L137
func TestAdminClearingAFloatingIPPortKeepsTheFloatingAddress(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	adminClient := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	created, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	pages, err := ports.List(adminClient, ports.ListOpts{DeviceID: created.ID}).AllPages(ctx)
	require.NoError(t, err)
	external, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	require.Len(t, external, 1)

	updated, err := ports.Update(ctx, adminClient, external[0].ID, ports.UpdateOpts{FixedIPs: []ports.IP{}}).Extract()

	require.NoError(t, err)
	assert.Empty(t, updated.FixedIPs)
	read, err := floatingips.Get(ctx, resources.service, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.FloatingIP, read.FloatingIP)
	require.NoError(t, floatingips.Delete(ctx, resources.service, created.ID).ExtractErr())
}
