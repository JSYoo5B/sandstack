package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Create one dedicated manager per instance so the fixture member keeps its role
// and token while both callers operate on the same project-owned ports.
func newPortMACManagerClient(
	t *testing.T, instance *httptest.Server, projectID string,
) *gophercloud.ServiceClient {
	t.Helper()
	admin := domainAdminClient(t, instance, false)
	user, err := users.Create(t.Context(), admin, users.CreateOpts{
		Name: "port-mac-manager", DomainID: "default", Password: grantUserPassword,
	}).Extract()
	require.NoError(t, err)
	pages, err := roles.List(admin, roles.ListOpts{Name: "manager"}).AllPages(t.Context())
	require.NoError(t, err)
	managerRoles, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	require.Len(t, managerRoles, 1)
	require.NoError(t, roles.Assign(t.Context(), admin, managerRoles[0].ID, roles.AssignOpts{
		UserID: user.ID, ProjectID: projectID,
	}).ExtractErr())
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, UserID: user.ID, Password: grantUserPassword,
		Scope: &gophercloud.AuthScope{ProjectID: projectID},
	})
	require.NoError(t, err)
	auth, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	granted, err := auth.ExtractRoles()
	require.NoError(t, err)
	assert.Contains(t, granted, tokens.Role{ID: managerRoles[0].ID, Name: managerRoles[0].Name})
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	return client
}

func assertPortMACChange(t *testing.T, before, after ports.Port, mac string, pairs []ports.AddressPair) {
	t.Helper()
	expected := before
	expected.MACAddress, expected.AllowedAddressPairs = mac, pairs
	assert.Equal(t, before.RevisionNumber+1, after.RevisionNumber)
	assert.False(t, after.UpdatedAt.Before(before.UpdatedAt))
	expected.RevisionNumber, expected.UpdatedAt = after.RevisionNumber, after.UpdatedAt
	assert.Equal(t, expected, after)
}

func TestGophercloudManagerUpdatesUnpluggedPortMACWithoutChangingIPAllocation(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	member, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	manager := newPortMACManagerClient(t, instance, projectID)
	firstNetwork, otherNetwork := createCustomMACNetwork(t, member), createCustomMACNetwork(t, member)
	const originalMAC = "02:aa:bb:cc:dd:21"
	original, err := ports.Create(t.Context(), member, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, Name: "manager MAC selection", Description: "preserved%2F+ port",
		MACAddress:          originalMAC,
		FixedIPs:            []ports.IP{{SubnetID: firstNetwork.subnet.ID, IPAddress: "198.18.99.2"}},
		AllowedAddressPairs: []ports.AddressPair{{IPAddress: "192.0.2.7"}},
	}).Extract()
	require.NoError(t, err)
	require.Empty(t, original.DeviceID)
	require.Empty(t, original.DeviceOwner)
	assert.Equal(t, []ports.AddressPair{{IPAddress: "192.0.2.7", MACAddress: originalMAC}}, original.AllowedAddressPairs)
	occupied, err := ports.Create(t.Context(), member, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, MACAddress: "02:aa:bb:cc:dd:23",
		FixedIPs: []ports.IP{{SubnetID: firstNetwork.subnet.ID, IPAddress: "198.18.99.3"}},
	}).Extract()
	require.NoError(t, err)
	other, err := ports.Create(t.Context(), member, ports.CreateOpts{
		NetworkID: otherNetwork.network.ID, MACAddress: "02:aa:bb:cc:dd:24",
	}).Extract()
	require.NoError(t, err)
	baselineQuota, err := quotas.GetDetail(t.Context(), member, projectID).Extract()
	require.NoError(t, err)
	selectedMAC := "02:aa:bb:cc:dd:22"
	for _, requested := range []string{originalMAC, selectedMAC} {
		_, err = ports.Update(t.Context(), member, original.ID, ports.UpdateOpts{MACAddress: &requested}).Extract()
		require.Error(t, err)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		read, err := ports.Get(t.Context(), member, original.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, original, read)
	}
	updated, err := ports.Update(t.Context(), manager, original.ID, ports.UpdateOpts{MACAddress: &selectedMAC}).Extract()
	require.NoError(t, err)
	assertPortMACChange(t, *original, *updated, selectedMAC, original.AllowedAddressPairs)
	// An explicitly equal value still needs permission, but a manager's no-op
	// preserves the whole current port, including revision and timestamps.
	unchanged, err := ports.Update(t.Context(), manager, original.ID, ports.UpdateOpts{MACAddress: &selectedMAC}).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, unchanged)
	occupiedMAC := occupied.MACAddress
	_, err = ports.Update(t.Context(), manager, original.ID, ports.UpdateOpts{MACAddress: &occupiedMAC}).Extract()
	require.Error(t, err)
	var collision gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &collision)
	require.Equal(t, http.StatusConflict, collision.Actual)
	assertPortNeutronError(t, collision.Body, "MacAddressInUse")
	preserved, err := ports.Get(t.Context(), member, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, preserved)
	crossNetworkMAC := other.MACAddress
	crossNetwork, err := ports.Update(t.Context(), manager, original.ID, ports.UpdateOpts{MACAddress: &crossNetworkMAC}).Extract()
	require.NoError(t, err)
	assertPortMACChange(t, *updated, *crossNetwork, crossNetworkMAC, original.AllowedAddressPairs)
	pages, err := ports.List(manager, ports.ListOpts{MACAddress: crossNetworkMAC}).AllPages(t.Context())
	require.NoError(t, err)
	matching, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.ElementsMatch(t, []ports.Port{*crossNetwork, *other}, matching)
	combinedMAC := "02:aa:bb:cc:dd:25"
	requestedPairs := []ports.AddressPair{{IPAddress: "192.0.2.8"}}
	combined, err := ports.Update(t.Context(), manager, original.ID, ports.UpdateOpts{
		MACAddress: &combinedMAC, AllowedAddressPairs: &requestedPairs,
	}).Extract()
	require.NoError(t, err)
	expectedPairs := []ports.AddressPair{{IPAddress: "192.0.2.8", MACAddress: combinedMAC}}
	assertPortMACChange(t, *crossNetwork, *combined, combinedMAC, expectedPairs)
	// A nil MACAddress pointer is omitted by ports.UpdateOpts; send explicit JSON
	// null through the same authenticated ServiceClient to request regeneration.
	var regenerated struct {
		Port ports.Port `json:"port"`
	}
	response, err := manager.Put(t.Context(), manager.ServiceURL("ports", original.ID),
		map[string]any{"port": map[string]any{"mac_address": nil}}, &regenerated,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)
	assertLocalUnicastMAC(t, regenerated.Port.MACAddress)
	assert.NotEqual(t, combinedMAC, regenerated.Port.MACAddress)
	assert.NotEqual(t, occupied.MACAddress, regenerated.Port.MACAddress)
	assertPortMACChange(t, *combined, regenerated.Port, regenerated.Port.MACAddress, expectedPairs)
	final, err := ports.Get(t.Context(), member, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &regenerated.Port, final)
	finalQuota, err := quotas.GetDetail(t.Context(), member, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baselineQuota, finalQuota)
	for _, id := range []string{original.ID, occupied.ID, other.ID} {
		require.NoError(t, ports.Delete(t.Context(), member, id).ExtractErr())
	}
}
