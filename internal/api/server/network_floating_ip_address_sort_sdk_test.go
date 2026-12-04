package server_test

import (
	"context"
	"net/http"
	"net/netip"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/models/l3.py#L73-L85
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L106-L117
func TestGophercloudSelectsTextuallySortedFloatingIPAddressForAssociation(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := resources.service
	var all []floatingips.FloatingIP
	bySuffix := make(map[byte]floatingips.FloatingIP)
	for range 9 {
		created, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
			FloatingNetworkID: resources.externalNetworkID,
			Description:       "preserved address sort metadata",
		}).Extract()
		require.NoError(t, err)
		address, err := netip.ParseAddr(created.FloatingIP)
		require.NoError(t, err)
		require.True(t, address.Is4())
		suffix := address.As4()[3]
		candidate := suffix == 3 || suffix == 9 || suffix == 10 || suffix == 11
		if candidate {
			require.NoError(t, attributestags.Add(t.Context(), client, "floatingips", created.ID, "address-choice").ExtractErr())
		}
		current, err := floatingips.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		all = append(all, *current)
		if candidate {
			bySuffix[suffix] = *current
		}
	}
	require.Len(t, bySuffix, 4)
	require.Less(t, bySuffix[10].FloatingIP, bySuffix[3].FloatingIP)
	ascending := []floatingips.FloatingIP{bySuffix[10], bySuffix[11], bySuffix[3], bySuffix[9]}
	descending := []floatingips.FloatingIP{bySuffix[9], bySuffix[3], bySuffix[11], bySuffix[10]}
	opts := floatingips.ListOpts{Tags: "address-choice", SortKey: "floating_ip_address", SortDir: "asc", Limit: 1}
	list := func(options floatingips.ListOpts) []floatingips.FloatingIP {
		t.Helper()
		pages, err := floatingips.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := floatingips.ExtractFloatingIPs(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, ascending, list(opts))
	descOpts := opts
	descOpts.SortDir = "desc"
	assert.Equal(t, descending, list(descOpts))
	portBefore, err := ports.Get(t.Context(), client, resources.portID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/floatingips/"+ascending[0].ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var selected floatingips.FloatingIP
	callbacks := 0
	err = floatingips.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := floatingips.ExtractFloatingIPs(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, ascending[0], selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.Equal(t, bySuffix[10].FloatingIP, selected.FloatingIP)
	associated, err := floatingips.Update(t.Context(), client, selected.ID,
		floatingips.UpdateOpts{PortID: &resources.portID}).Extract()
	require.NoError(t, err)
	want := selected
	want.PortID, want.FixedIP, want.RouterID = resources.portID, resources.fixedIP, resources.routerID
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(associated))
	// The live view changes status after the association response's prior status.
	want.Status = "ACTIVE"
	ascending[0], descending[3] = want, want
	assert.Equal(t, withoutRevisionState(ascending), withoutRevisionState(list(opts)))
	assert.Equal(t, withoutRevisionState(descending), withoutRevisionState(list(descOpts)))
	portAfter, err := ports.Get(t.Context(), client, resources.portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, portBefore, portAfter)
	_, err = floatingips.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range all {
		if expected.ID == want.ID {
			expected = want
		}
		current, err := floatingips.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&expected), withoutRevisionState(current))
	}
}
