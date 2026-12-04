package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L1786-L1801
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
func TestGophercloudRestartsFloatingIPPagesFromDeletedMarkerAndAssociatesFirst(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := resources.service
	var candidates []floatingips.FloatingIP
	for range 3 {
		created, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
			FloatingNetworkID: resources.externalNetworkID, Description: "preserved marker candidate",
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, attributestags.Add(t.Context(), client, "floatingips", created.ID, "marker-choice").ExtractErr())
		current, err := floatingips.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		candidates = append(candidates, *current)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	stale, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, Description: "deleted marker",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, floatingips.Delete(t.Context(), client, stale.ID).ExtractErr())
	_, err = floatingips.Get(t.Context(), client, stale.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	opts := floatingips.ListOpts{Tags: "marker-choice", Limit: 1, Marker: stale.ID}
	list := func() []floatingips.FloatingIP {
		t.Helper()
		pages, err := floatingips.List(client, opts).AllPages(t.Context())
		require.NoError(t, err)
		found, err := floatingips.ExtractFloatingIPs(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, candidates, list())
	portBefore, err := ports.Get(t.Context(), client, resources.portID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/floatingips/"+candidates[0].ID+"/unavailable-detail", "",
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
		assert.Equal(t, candidates[0], selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	associated, err := floatingips.Update(t.Context(), client, selected.ID,
		floatingips.UpdateOpts{PortID: &resources.portID}).Extract()
	require.NoError(t, err)
	want := selected
	want.PortID, want.FixedIP, want.RouterID = resources.portID, resources.fixedIP, resources.routerID
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(associated))
	// Mutation responses retain the prior status; the live read becomes ACTIVE.
	want.Status = "ACTIVE"
	candidates[0] = want
	assert.Equal(t, withoutRevisionState(candidates), withoutRevisionState(list()))
	portAfter, err := ports.Get(t.Context(), client, resources.portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, portBefore, portAfter)
	_, err = floatingips.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range candidates {
		current, err := floatingips.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&expected), withoutRevisionState(current))
	}
}
