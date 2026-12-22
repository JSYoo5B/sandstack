package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// The native address column is text, not a numeric IP address type.
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/models/l3.py#L73-L85
func TestFloatingIPAddressPagesUseTextOrderAndKeepAssociationFaultIndependent(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/24")
	projectID := f.seed.ProjectID
	addresses := []string{"203.0.113.3", "203.0.113.9", "203.0.113.10"}
	floatingIPs := make([]domain.FloatingIP, 0, len(addresses))
	for _, address := range addresses {
		floatingIP, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
			NetworkID: f.external.ID, FloatingAddress: netip.MustParseAddr(address),
		})
		require.NoError(t, err)
		floatingIPs = append(floatingIPs, floatingIP)
	}
	for _, tc := range []struct {
		name  string
		order []app.SortKey
		want  []domain.FloatingIP
	}{
		{"ascending", []app.SortKey{{Field: "floating_ip_address"}}, []domain.FloatingIP{floatingIPs[2], floatingIPs[0], floatingIPs[1]}},
		{"descending", []app.SortKey{{Field: "floating_ip_address", Descending: true}}, []domain.FloatingIP{floatingIPs[1], floatingIPs[0], floatingIPs[2]}},
		{"default IDs", []app.SortKey(nil), floatingIPs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marker string
			for i, want := range tc.want {
				options := app.FloatingIPPageOptions{
					PageOptions: app.PageOptions{Marker: marker, Limit: 1, Sort: tc.order},
				}
				page, err := f.service.ListFloatingIPsPage(projectID, app.FloatingIPListFilter{}, options)
				require.NoError(t, err)
				assert.Equal(t, []domain.FloatingIP{want}, page.Items)
				assert.Equal(t, app.PageLinks{
					Next: true, Previous: true, NextMarker: want.ID, PreviousMarker: want.ID,
				}, page.PageLinks)
				if i > 0 {
					options.Marker = want.ID
					options.Reverse = true
					previous, err := f.service.ListFloatingIPsPage(projectID, app.FloatingIPListFilter{}, options)
					require.NoError(t, err)
					assert.Equal(t, []domain.FloatingIP{tc.want[i-1]}, previous.Items)
				}
				marker = want.ID
			}
		})
	}
	filter := app.FloatingIPListFilter{FloatingAddresses: []string{addresses[1]}}
	page, err := f.service.ListFloatingIPsPage(projectID, filter, app.FloatingIPPageOptions{
		PageOptions: app.PageOptions{Marker: floatingIPs[0].ID, Limit: 1, Sort: []app.SortKey{{Field: "floating_ip_address"}}},
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.FloatingIP{floatingIPs[1]}, page.Items)
	selected := floatingIPs[2]
	require.NoError(t, f.service.SetFloatingIPUnavailableDetail(selected.ID, true))
	associated, err := f.service.UpdateFloatingIP(projectID, selected.ID, app.FloatingIPUpdate{PortID: &f.port.ID})
	require.NoError(t, err)
	assert.Equal(t, f.port.ID, associated.PortID)
	page, err = f.service.ListFloatingIPsPage(projectID, app.FloatingIPListFilter{}, app.FloatingIPPageOptions{
		PageOptions: app.PageOptions{Limit: 1, Sort: []app.SortKey{{Field: "floating_ip_address"}}},
	})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, selected.ID, page.Items[0].ID)
	assert.Equal(t, domain.FloatingIPStatusActive, page.Items[0].Status)
	assert.Equal(t, f.port.ID, page.Items[0].PortID)
	assert.Equal(t, f.port.FixedIP, page.Items[0].FixedIP)
	assert.Equal(t, f.router.ID, page.Items[0].RouterID)
	_, err = f.service.GetFloatingIPDetail(projectID, selected.ID)
	assert.ErrorIs(t, err, app.ErrFloatingIPDetailUnavailable)
	current, err := f.service.GetFloatingIPDetail(projectID, selected.ID)
	require.NoError(t, err)
	assert.Equal(t, page.Items[0], current)
}
