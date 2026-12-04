package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestUpdateFloatingIPRouterSelection(t *testing.T) {
	// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1446-L1492
	for _, tc := range []struct {
		name          string
		initialPort   bool
		initialSecond bool
		portChange    string
		routerChange  string
		wantPort      bool
		wantSecond    bool
		wantRouter    bool
	}{
		{name: "router-only replacement", routerChange: "second", wantSecond: true, wantRouter: true},
		{name: "router-only null preserves host", routerChange: "clear", wantRouter: true},
		{name: "router-only description preserves host", wantRouter: true},
		{
			name:       "router-only explicit null port replacement",
			portChange: "clear", routerChange: "second", wantSecond: true, wantRouter: true,
		},
		{
			name:       "new port preserves old hosting router",
			portChange: "same", routerChange: "second", wantPort: true, wantRouter: true,
		},
		{
			name:       "new port with automatic selection preserves host",
			portChange: "same", wantPort: true, wantRouter: true,
		},
		{
			name: "associated router-only update", initialPort: true,
			routerChange: "second", wantPort: true, wantSecond: true, wantRouter: true,
		},
		{
			name: "same port explicit router", initialPort: true, portChange: "same",
			routerChange: "second", wantPort: true, wantSecond: true, wantRouter: true,
		},
		{
			name: "null router selects automatically", initialPort: true,
			initialSecond: true, routerChange: "clear", wantPort: true, wantRouter: true,
		},
		{
			name: "omitted router selects automatically", initialPort: true,
			initialSecond: true, wantPort: true, wantRouter: true,
		},
		{
			name: "disassociate and replace router", initialPort: true,
			portChange: "clear", routerChange: "second", wantSecond: true, wantRouter: true,
		},
		{name: "disassociate with null router", initialPort: true, portChange: "clear", routerChange: "clear"},
		{name: "disassociate with omitted router", initialPort: true, portChange: "clear"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFloatingIPFixture(t, "203.0.113.0/28")
			projectID := f.seed.ProjectID
			second, err := f.service.CreateRouterWithGateway(projectID, "other edge", "", true,
				app.RouterGatewayUpdate{NetworkID: f.external.ID})
			require.NoError(t, err)
			initial := app.FloatingIPCreate{NetworkID: f.external.ID, RouterID: f.router.ID}
			if tc.initialSecond {
				initial.RouterID = second.ID
			}
			if tc.initialPort {
				initial.PortID = f.port.ID
			}
			created, err := f.service.CreateFloatingIP(projectID, initial)
			require.NoError(t, err)
			description := "updated description"
			changes := app.FloatingIPUpdate{Description: &description}
			if tc.portChange != "" {
				portID := ""
				if tc.portChange == "same" {
					portID = f.port.ID
				}
				changes.PortID = &portID
			}
			if tc.routerChange != "" {
				routerID := ""
				if tc.routerChange == "second" {
					routerID = second.ID
				}
				changes.RouterID = &routerID
			}

			updated, err := f.service.UpdateFloatingIP(projectID, created.ID, changes)

			require.NoError(t, err)
			wantRouterID := ""
			if tc.wantRouter {
				wantRouterID = f.router.ID
				if tc.wantSecond {
					wantRouterID = second.ID
				}
			}
			assert.Equal(t, wantRouterID, updated.RouterID)
			assert.Equal(t, description, updated.Description)
			wantStatus := domain.FloatingIPStatusDown
			if tc.initialPort {
				wantStatus = domain.FloatingIPStatusActive
			}
			assert.Equal(t, wantStatus, updated.Status)
			if tc.wantPort {
				assert.Equal(t, f.port.ID, updated.PortID)
				assert.Equal(t, f.port.FixedIP, updated.FixedIP)
			} else {
				assert.Empty(t, updated.PortID)
				assert.False(t, updated.FixedIP.IsValid())
			}
			read, err := f.service.GetFloatingIP(projectID, created.ID)
			require.NoError(t, err)
			wantStatus = domain.FloatingIPStatusDown
			if tc.wantPort {
				wantStatus = domain.FloatingIPStatusActive
			}
			assert.Equal(t, wantStatus, read.Status)
			if updated.Status != wantStatus {
				updated.RevisionNumber++
			}
			updated.Status = wantStatus
			assert.Equal(t, updated, read)
		})
	}
}

func TestUpdateFloatingIPRouterFailurePreservesAssociationAndDescription(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/28")
	projectID := f.seed.ProjectID
	foreign, err := f.service.CreateRouterWithGateway("other-project", "foreign", "", true,
		app.RouterGatewayUpdate{NetworkID: f.external.ID})
	require.NoError(t, err)
	withoutGateway, err := f.service.CreateRouter(projectID, "isolated", "", true)
	require.NoError(t, err)
	created, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: f.port.ID, Description: "original",
	})
	require.NoError(t, err)
	before, err := f.service.GetFloatingIP(projectID, created.ID)
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		routerID string
		want     error
	}{
		{name: "unknown", routerID: fixtureID(99), want: app.ErrRouterNotFound},
		{name: "foreign", routerID: foreign.ID, want: app.ErrRouterNotFound},
		{name: "without gateway", routerID: withoutGateway.ID, want: app.ErrFloatingIPRouterGatewayMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			description := "must not be stored"

			_, updateErr := f.service.UpdateFloatingIP(projectID, created.ID, app.FloatingIPUpdate{
				RouterID: &tc.routerID, Description: &description,
			})

			assert.ErrorIs(t, updateErr, tc.want)
			after, err := f.service.GetFloatingIP(projectID, created.ID)
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}
