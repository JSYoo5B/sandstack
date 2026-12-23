package network_test

import (
	"errors"
	"net/netip"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPortUpdateUnavailableValidFailureIsAtomicAndRetryRevisesOnce(t *testing.T) {
	service, original, _, now, generated := newMACUpdateFixture(t)
	*now = now.AddDate(0, 0, 1)
	name, mac := "updated", "fa:16:3e:01:02:05"
	pairs := []domain.AddressPair{{IPAddress: "192.0.2.8"}}
	changes := app.PortUpdate{
		Name: &name, MACAddress: &mac, AllowedAddressPairs: &pairs,
		FixedIPs:         &[]app.FixedIPRequest{{Address: netip.MustParseAddr("10.42.0.4")}},
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "pxe.efi", 4)},
	}
	beforeIDs, beforeQuota := *generated, service.QuotaDetails("owner")
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))

	_, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Equal(t, original, current)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
	retry, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, name, retry.Name)
	assert.Equal(t, mac, retry.MACAddress)
	assert.Equal(t, (*changes.FixedIPs)[0].Address, retry.FixedIP)
	assert.Equal(t, mac, retry.AllowedAddressPairs[0].MACAddress)
	assert.Equal(t, original.RevisionNumber+1, retry.RevisionNumber)
	assert.Equal(t, *now, retry.UpdatedAt)
	assert.Equal(t, original.DeviceID, retry.DeviceID)
	assert.Equal(t, original.CreatedAt, retry.CreatedAt)
	lease, err := service.CreatePort("owner", original.NetworkID, "released-old-address", false, nil)
	require.NoError(t, err)
	assert.Equal(t, original.FixedIP, lease.FixedIP)
}

func TestPortUpdateUnavailableValidationAndOtherPortsPreservePendingFailure(t *testing.T) {
	service, original, other, _, _ := newMACUpdateFixture(t)
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	_, err := service.UpdatePortWithMACAccess("other", original.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	_, err = service.UpdatePortWithMACAccess("owner", "missing", app.PortUpdate{}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	_, err = service.UpdatePortWithMACAccess("owner", original.ID,
		app.PortUpdate{MACAddress: &original.MACAddress}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortMACUpdateForbidden)
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{Address: netip.MustParseAddr("192.0.2.9")}},
	}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork)
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "a", 0), dhcpOption("bootfile-name", "b", 4),
		},
	}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	_, err = service.UpdatePortWithMACAccess("owner", other.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	require.NoError(t, err)

	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable, "valid no-op consumes the still-pending failure")
	unchanged, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	require.NoError(t, err)
	assert.Equal(t, original, unchanged)
}

func TestPortUpdateUnavailableInternalDeviceUpdatesAndReadsBypass(t *testing.T) {
	service, original, _, _, _ := newMACUpdateFixture(t)
	group, err := service.CreateSecurityGroup("owner", "device-group", "", true)
	require.NoError(t, err)
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	_, err = service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, service.ListPorts("owner", app.PortListFilter{}))
	assert.NotEmpty(t, service.DevicePorts("owner", original.DeviceID))
	updated, err := service.SetPortSecurityGroups("owner", original.ID, []string{group.ID}, false)
	require.NoError(t, err, "the Nova-facing device security-group update bypasses the client fault")
	assert.Equal(t, []string{group.ID}, updated.SecurityGroups)
	name := "internal"
	updated, err = service.UpdatePort("owner", original.ID, app.PortUpdate{Name: &name})
	require.NoError(t, err)

	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Equal(t, updated, current)
}

func TestPortUpdateUnavailableCancelIsIdempotentAndChecksTarget(t *testing.T) {
	service, original, _, _, _ := newMACUpdateFixture(t)
	assert.ErrorIs(t, service.SetPortUpdateUnavailable("missing", true), app.ErrPortNotFound)
	assert.ErrorIs(t, service.SetPortUpdateUnavailable("missing", false), app.ErrPortNotFound)
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, false))
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, false))
	_, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	require.NoError(t, err)
}

func TestPortUpdateUnavailableConcurrentRequestsConsumeExactlyOnce(t *testing.T) {
	service, original, _, _, _ := newMACUpdateFixture(t)
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	name := "concurrent"
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			_, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{Name: &name}, app.PortMACUpdateAccess{})
			results <- err
		})
	}
	workers.Wait()
	close(results)
	failed, succeeded := 0, 0
	for err := range results {
		if errors.Is(err, app.ErrPortUpdateUnavailable) {
			failed++
			continue
		}
		require.NoError(t, err)
		succeeded++
	}
	assert.Equal(t, 1, failed)
	assert.Equal(t, 15, succeeded)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Equal(t, name, current.Name)
	assert.Equal(t, original.RevisionNumber+1, current.RevisionNumber)
}

func TestPortUpdateUnavailableGatewayRollbackRestoresPendingFailure(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	router, err := service.CreateRouterWithGateway(seed.ProjectID, "gateway", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	require.NotNil(t, router.Gateway)
	port, err := service.GetPort("", router.Gateway.PortID)
	require.NoError(t, err)
	require.NoError(t, service.SetPortUpdateUnavailable(port.ID, true))

	_, err = service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{},
		Routes:  []domain.RouterRoute{{Destination: netip.MustParsePrefix("198.51.100.0/24"), NextHop: netip.MustParseAddr("192.0.2.9")}},
	})
	require.ErrorIs(t, err, app.ErrInvalidRouterRoutes)
	current, err := service.GetPort("", port.ID)
	require.NoError(t, err)
	assert.Equal(t, port, current)
	currentRouter, err := service.GetRouter(seed.ProjectID, router.ID)
	require.NoError(t, err)
	assert.Equal(t, router, currentRouter)
	_, err = service.UpdatePortWithMACAccess("", port.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable, "rollback restores the existing port's pending state")
}

func TestPortUpdateUnavailableEveryDeletionPathPreventsIDReuseLeak(t *testing.T) {
	for _, path := range []string{"ordinary", "reset", "interface", "interface-by-port", "gateway-clear", "gateway-router-delete", "floating"} {
		t.Run(path, func(t *testing.T) {
			seed, external, externalSubnet, _ := newExternalNetworkFixture("203.0.113.0/29")
			counter, forcedID := 0, ""
			service := app.NewWithExternalNetwork(seed, external, externalSubnet, func() string {
				if forcedID != "" {
					id := forcedID
					forcedID = ""
					return id
				}
				counter++
				return fixtureID(10000 + counter)
			})
			var port domain.Port
			var remove func() error
			var err error
			switch path {
			case "ordinary", "reset":
				port, err = service.CreatePort(seed.ProjectID, seed.ID, "ordinary", false, nil)
				require.NoError(t, err)
				remove = func() error { return service.DeletePort(seed.ProjectID, port.ID) }
				if path == "reset" {
					remove = func() error { service.Reset(); return nil }
				}
			case "interface", "interface-by-port":
				subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{CIDR: netip.MustParsePrefix("10.42.0.0/24")})
				require.NoError(t, err)
				router, err := service.CreateRouter(seed.ProjectID, "router", "", true)
				require.NoError(t, err)
				if path == "interface" {
					port, err = service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
					require.NoError(t, err)
					remove = func() error {
						_, err := service.RemoveRouterInterface(seed.ProjectID, router.ID, subnet.ID)
						return err
					}
				} else {
					port, err = service.CreatePort(seed.ProjectID, seed.ID, "interface", false, &subnet.ID)
					require.NoError(t, err)
					port, err = service.AddRouterInterfaceByPort(seed.ProjectID, router.ID, port.ID)
					require.NoError(t, err)
					remove = func() error {
						_, err := service.RemoveRouterInterfaceByPort(seed.ProjectID, router.ID, port.ID, subnet.ID)
						return err
					}
				}
			case "gateway-clear", "gateway-router-delete":
				router, err := service.CreateRouterWithGateway(seed.ProjectID, "gateway", "", true,
					app.RouterGatewayUpdate{NetworkID: external.ID})
				require.NoError(t, err)
				port, err = service.GetPort("", router.Gateway.PortID)
				require.NoError(t, err)
				remove = func() error { return service.DeleteRouter(seed.ProjectID, router.ID) }
				if path == "gateway-clear" {
					remove = func() error {
						_, err := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Gateway: &app.RouterGatewayUpdate{}})
						return err
					}
				}
			case "floating":
				floating, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
				require.NoError(t, err)
				port, err = service.GetPort("", floating.FloatingPortID)
				require.NoError(t, err)
				remove = func() error { return service.DeleteFloatingIP(seed.ProjectID, floating.ID) }
			}
			require.NoError(t, service.SetPortUpdateUnavailable(port.ID, true))
			require.NoError(t, remove())
			assert.ErrorIs(t, service.SetPortUpdateUnavailable(port.ID, false), app.ErrPortNotFound)
			forcedID = port.ID
			recreated, err := service.CreatePort(seed.ProjectID, seed.ID, "reused-id", false, nil)
			require.NoError(t, err)
			require.Equal(t, port.ID, recreated.ID)
			_, err = service.UpdatePortWithMACAccess(seed.ProjectID, recreated.ID, app.PortUpdate{}, app.PortMACUpdateAccess{})
			require.NoError(t, err, "a new port must not inherit the deleted port's pending failure")
		})
	}
}
