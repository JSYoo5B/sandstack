package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L1786-L1801
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
func TestFloatingIPPagesIgnoreMissingAndPrivateMarkersWithoutConsumingDetailFault(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/24")
	projectID := f.seed.ProjectID
	owned := make([]domain.FloatingIP, 0, 3)
	for _, description := range []string{"selected", "excluded", "selected"} {
		floatingIP, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
			NetworkID: f.external.ID, Description: description,
		})
		require.NoError(t, err)
		owned = append(owned, floatingIP)
	}
	foreign, err := f.service.CreateFloatingIP("foreign", app.FloatingIPCreate{NetworkID: f.external.ID})
	require.NoError(t, err)
	require.Less(t, owned[0].ID, owned[1].ID)
	require.Less(t, owned[1].ID, owned[2].ID)
	require.NoError(t, f.service.SetFloatingIPUnavailableDetail(owned[0].ID, true))
	filter := app.FloatingIPListFilter{Descriptions: []string{"selected"}}

	for _, reverse := range []bool{false, true} {
		options := app.FloatingIPPageOptions{PageOptions: app.PageOptions{Limit: 1, Reverse: reverse}}
		baseline, err := f.service.ListFloatingIPsPage(projectID, filter, options)
		require.NoError(t, err)
		require.Len(t, baseline.Items, 1)
		for _, marker := range []string{"missing", foreign.ID} {
			options.Marker = marker
			page, err := f.service.ListFloatingIPsPage(projectID, filter, options)
			require.NoError(t, err)
			assert.Equal(t, baseline, page)
		}
		options.Marker = owned[1].ID
		page, err := f.service.ListFloatingIPsPage(projectID, filter, options)
		require.NoError(t, err)
		want := owned[2]
		if reverse {
			want = owned[0]
		}
		assert.Equal(t, []domain.FloatingIP{want}, page.Items)
	}
	for _, marker := range []string{"missing", foreign.ID, owned[1].ID} {
		page, err := f.service.ListFloatingIPsPage(projectID, filter, app.FloatingIPPageOptions{
			PageOptions: app.PageOptions{Marker: marker, Reverse: true},
		})
		require.NoError(t, err)
		assert.Equal(t, []domain.FloatingIP{owned[0], owned[2]}, page.Items)
		assert.Empty(t, page.NextMarker)
		assert.Empty(t, page.PreviousMarker)
	}
	require.NoError(t, f.service.DeleteFloatingIP(projectID, owned[1].ID))
	page, err := f.service.ListFloatingIPsPage(projectID, filter, app.FloatingIPPageOptions{
		PageOptions: app.PageOptions{Marker: owned[1].ID, Limit: 1},
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.FloatingIP{owned[0]}, page.Items)
	_, err = f.service.GetFloatingIPDetail(projectID, owned[0].ID)
	assert.ErrorIs(t, err, app.ErrFloatingIPDetailUnavailable)
	current, err := f.service.GetFloatingIPDetail(projectID, owned[0].ID)
	require.NoError(t, err)
	assert.Equal(t, owned[0], current)
}
