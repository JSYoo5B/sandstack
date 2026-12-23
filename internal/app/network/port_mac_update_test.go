package network_test

import (
	"net/netip"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMACUpdateFixture(t *testing.T) (*app.Service, domain.Port, domain.Port, *time.Time, *int) {
	t.Helper()
	service, generated := newNetworkQuotaFixture()
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	service.WithClock(func() time.Time { return now })
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{CIDR: netip.MustParsePrefix("10.42.0.0/29")})
	require.NoError(t, err)
	firstMAC, secondMAC := "fa:16:3e:01:02:03", "fa:16:3e:01:02:04"
	pairs := []domain.AddressPair{{IPAddress: "192.0.2.7"}}
	first, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		MACAddress: &firstMAC, Security: app.PortSecurity{AllowedAddressPairs: &pairs},
	})
	require.NoError(t, err)
	first, err = service.BindPort("owner", first.ID, "device", domain.DeviceOwnerCompute)
	require.NoError(t, err)
	noHost := ""
	first, err = service.UpdatePort("owner", first.ID, app.PortUpdate{
		PortBindingUpdate: app.PortBindingUpdate{BindingHost: &noHost},
	})
	require.NoError(t, err)
	second, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &secondMAC})
	require.NoError(t, err)
	return service, first, second, &now, generated
}

func TestPortMACUpdatePreservesBindingLeaseAndOldPairsUnlessExplicitlyChanged(t *testing.T) {
	service, original, _, now, generated := newMACUpdateFixture(t)
	*now = now.Add(time.Minute)
	mac := "fa:16:3e:01:02:05"
	beforeIDs, beforeQuota := *generated, service.QuotaDetails("owner")
	updated, err := service.UpdatePortWithMACAccess("owner", original.ID,
		app.PortUpdate{MACAddress: &mac}, app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err, "a device without a host leaves the VIF unbound")
	assert.Equal(t, mac, updated.MACAddress)
	assert.Equal(t, original.ID, updated.ID)
	assert.Equal(t, original.DeviceID, updated.DeviceID)
	assert.Equal(t, original.DeviceOwner, updated.DeviceOwner)
	assert.Equal(t, original.FixedIP, updated.FixedIP)
	assert.Equal(t, original.AllowedAddressPairs, updated.AllowedAddressPairs)
	assert.Equal(t, original.CreatedAt, updated.CreatedAt)
	assert.Equal(t, *now, updated.UpdatedAt)
	assert.Equal(t, original.RevisionNumber+1, updated.RevisionNumber)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))

	*now = now.Add(time.Minute)
	newMAC := "fa:16:3e:01:02:06"
	pairs := []domain.AddressPair{{IPAddress: "192.0.2.8"}}
	combined, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		MACAddress: &newMAC, AllowedAddressPairs: &pairs,
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "pxe.efi", 4)},
	}, app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, []domain.AddressPair{{IPAddress: "192.0.2.8", MACAddress: newMAC}}, combined.AllowedAddressPairs)
	assert.Equal(t, updated.RevisionNumber+1, combined.RevisionNumber)
	assert.Equal(t, original.FixedIP, combined.FixedIP)
}

func TestPortMACUpdateExplicitSameValueStillRequiresPermission(t *testing.T) {
	service, original, _, now, generated := newMACUpdateFixture(t)
	*now = now.Add(time.Minute)
	mac := original.MACAddress
	_, err := service.UpdatePort("owner", original.ID, app.PortUpdate{MACAddress: &mac})
	assert.ErrorIs(t, err, app.ErrPortMACUpdateForbidden)
	_, err = service.UpdatePortWithMACAccess("other", original.ID, app.PortUpdate{MACAddress: &mac},
		app.PortMACUpdateAccess{Admin: true})
	assert.ErrorIs(t, err, app.ErrPortNotFound, "access flags do not bypass port ownership visibility")
	beforeIDs := *generated
	unchanged, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{MACAddress: &mac},
		app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, original, unchanged)
	assert.Equal(t, beforeIDs, *generated)
}

func TestPortMACUpdateSharedNetworkRequiresAdminOrService(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "target"))
	require.NoError(t, err)
	port, err := service.CreatePort("target", fixtureID(1000), "shared-network-port", false, nil)
	require.NoError(t, err)
	mac := "fa:16:3e:01:02:03"
	_, err = service.UpdatePortWithMACAccess("target", port.ID, app.PortUpdate{MACAddress: &mac},
		app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrPortMACUpdateForbidden)
	for _, access := range []app.PortMACUpdateAccess{{Admin: true}, {Service: true}} {
		updated, err := service.UpdatePortWithMACAccess("target", port.ID, app.PortUpdate{MACAddress: &mac}, access)
		require.NoError(t, err)
		assert.Equal(t, mac, updated.MACAddress)
		mac = "fa:16:3e:01:02:04"
	}
}

func TestPortMACUpdateServiceOwnerGuardPrecedesOtherValidation(t *testing.T) {
	service, _, candidate, _, generated := newMACUpdateFixture(t)
	managed, err := service.BindPort("owner", candidate.ID, "dhcp-device", "network:dhcp")
	require.NoError(t, err)
	beforeIDs := *generated
	mac := "fa:16:3e:01:02:05"
	_, err = service.UpdatePortWithMACAccess("owner", managed.ID, app.PortUpdate{
		MACAddress: &mac, FixedIPs: &[]app.FixedIPRequest{{Address: netip.MustParseAddr("192.0.2.9")}},
	}, app.PortMACUpdateAccess{Manager: true})
	require.ErrorIs(t, err, app.ErrUnsupportedPortDeviceOwner)
	var unsupported *app.UnsupportedPortDeviceOwnerError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, managed.ID, unsupported.PortID)
	assert.Equal(t, managed.DeviceOwner, unsupported.DeviceOwner)
	empty := ""
	_, err = service.UpdatePortWithMACAccess("owner", managed.ID, app.PortUpdate{MACAddress: &empty},
		app.PortMACUpdateAccess{Admin: true})
	assert.ErrorIs(t, err, app.ErrUnsupportedPortDeviceOwner)
	unchanged, err := service.UpdatePortWithMACAccess("owner", managed.ID, app.PortUpdate{MACAddress: &managed.MACAddress},
		app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, managed, unchanged)
	assert.Equal(t, beforeIDs, *generated)
}

func TestPortMACUpdateFixedIPFailurePrecedesMACDuplicateAndLateErrorsRollback(t *testing.T) {
	service, original, occupied, _, generated := newMACUpdateFixture(t)
	name := "must-not-apply"
	beforeIDs, beforeQuota := *generated, service.QuotaDetails("owner")
	_, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		Name: &name, MACAddress: &occupied.MACAddress,
		FixedIPs: &[]app.FixedIPRequest{{Address: occupied.FixedIP}},
	}, app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrPortIPAlreadyAllocated)
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{MACAddress: &occupied.MACAddress},
		app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrPortMACAddressInUse)
	newMAC := "fa:16:3e:01:02:05"
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		MACAddress: &newMAC, Name: &name,
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "a", 0), dhcpOption("bootfile-name", "b", 4),
		},
	}, app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	pairs := []domain.AddressPair{
		{IPAddress: "192.0.2.8"}, {IPAddress: "192.0.2.8", MACAddress: newMAC},
	}
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{
		MACAddress: &newMAC, Name: &name, AllowedAddressPairs: &pairs,
	}, app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrDuplicateAddressPair)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Equal(t, original, current)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
}

func TestPortMACUpdateRegenerationIgnoresGlobalResourceIDsButSkipsCurrentAndNetworkMACs(t *testing.T) {
	currentID, peerID, collisionSeed := fixtureID(21000), fixtureID(22000), fixtureID(23000)
	peerMAC := generatedMACForID(t, collisionSeed)
	ids := []string{currentID, peerID, currentID, collisionSeed, peerID}
	index := 0
	service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string {
		if index == len(ids) {
			return ""
		}
		id := ids[index]
		index++
		return id
	})
	original, err := service.CreatePort("owner", fixtureID(1000), "original", false, nil)
	require.NoError(t, err)
	peer, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &peerMAC})
	require.NoError(t, err)
	empty := ""
	updated, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{MACAddress: &empty},
		app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, original.ID, updated.ID)
	assert.Equal(t, generatedMACForID(t, peerID), updated.MACAddress,
		"an existing port ID may be entropy when its derived MAC is unused")
	assert.NotEqual(t, original.MACAddress, updated.MACAddress)
	assert.Equal(t, 5, index)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.Port)
	currentPeer, err := service.GetPort("owner", peer.ID)
	require.NoError(t, err)
	assert.Equal(t, peer, currentPeer)
}

func TestPortMACUpdateRegenerationAllowsMACUsedOnAnotherNetwork(t *testing.T) {
	seedID := fixtureID(23000)
	otherMAC := generatedMACForID(t, seedID)
	ids := []string{fixtureID(21000), fixtureID(22000), seedID}
	index := 0
	service := app.NewWithExternalNetwork(
		domain.Network{ID: fixtureID(1000), ProjectID: "owner"},
		domain.Network{ID: fixtureID(2000), ProjectID: "owner"}, domain.Subnet{},
		func() string { id := ids[index]; index++; return id },
	)
	custom := "fa:16:3e:01:02:03"
	original, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &custom})
	require.NoError(t, err)
	_, err = service.CreatePortWithRequest("owner", fixtureID(2000), app.PortCreate{MACAddress: &otherMAC})
	require.NoError(t, err)
	empty := ""
	updated, err := service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{MACAddress: &empty},
		app.PortMACUpdateAccess{Manager: true})
	require.NoError(t, err)
	assert.Equal(t, otherMAC, updated.MACAddress)
	assert.Equal(t, original.ID, updated.ID)
	_, err = service.GetPort("owner", seedID)
	assert.ErrorIs(t, err, app.ErrPortNotFound, "regeneration creates no new port resource")
}

func TestPortMACUpdateGenerationFailureIsAtomic(t *testing.T) {
	for _, failure := range []string{"empty", "repeated-current"} {
		t.Run(failure, func(t *testing.T) {
			id := fixtureID(21000)
			calls := 0
			service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string {
				calls++
				if calls > 1 && failure == "empty" {
					return ""
				}
				return id
			})
			original, err := service.CreatePort("owner", fixtureID(1000), "original", false, nil)
			require.NoError(t, err)
			empty, name := "", "must-not-apply"
			_, err = service.UpdatePortWithMACAccess("owner", original.ID, app.PortUpdate{MACAddress: &empty, Name: &name},
				app.PortMACUpdateAccess{Manager: true})
			require.ErrorIs(t, err, app.ErrPortMACAddressGeneration)
			var generation *app.PortMACAddressGenerationError
			require.ErrorAs(t, err, &generation)
			assert.Equal(t, original.NetworkID, generation.NetworkID)
			current, err := service.GetPort("owner", original.ID)
			require.NoError(t, err)
			assert.Equal(t, original, current)
			assert.Equal(t, 1, service.QuotaDetails("owner").Used.Port)
		})
	}
}
