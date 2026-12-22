package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/addressgroups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/security/addressgroups/requests.go
func TestGophercloudManagesAddressGroups(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()

	first, err := addressgroups.Create(ctx, client, addressgroups.CreateOpts{
		Name: "a", Addresses: []string{"10.0.0.0/24"},
	}).Extract()
	require.NoError(t, err)
	_, err = addressgroups.Create(ctx, client, addressgroups.CreateOpts{Name: "b", Addresses: []string{}}).Extract()
	require.NoError(t, err)
	description := "peers"
	updated, err := addressgroups.Update(ctx, client, first.ID, addressgroups.UpdateOpts{
		Description: &description,
	}).Extract()
	require.NoError(t, err)
	added, err := addressgroups.AddAddresses(ctx, client, first.ID, addressgroups.UpdateAddressesOpts{
		Addresses: []string{"10.0.1.0/24"},
	}).Extract()
	require.NoError(t, err)
	removed, err := addressgroups.RemoveAddresses(ctx, client, first.ID, addressgroups.UpdateAddressesOpts{
		Addresses: []string{"10.0.0.0/24"},
	}).Extract()
	require.NoError(t, err)
	shown, err := addressgroups.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	pages, err := addressgroups.List(client, addressgroups.ListOpts{
		Limit: 1, SortKey: "name", SortDir: "desc",
	}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := addressgroups.ExtractGroups(pages)
	require.NoError(t, err)
	require.NoError(t, addressgroups.Delete(ctx, client, first.ID).ExtractErr())
	_, missing := addressgroups.Get(ctx, client, first.ID).Extract()

	assert.Equal(t, "peers", updated.Description)
	assert.Equal(t, []string{"10.0.0.0/24", "10.0.1.0/24"}, added.Addresses)
	assert.Equal(t, []string{"10.0.1.0/24"}, removed.Addresses)
	assert.Equal(t, removed, shown)
	require.Len(t, listed, 2)
	assert.Equal(t, "b", listed[0].Name)
	assert.Equal(t, "a", listed[1].Name)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}
