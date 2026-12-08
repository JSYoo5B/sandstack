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

func dhcpOption(name, value string, version int) app.ExtraDHCPOptionChange {
	return app.ExtraDHCPOptionChange{Name: name, Value: &value, IPVersion: version}
}

func TestPortExtraDHCPOptionsCreateAndDetachedProjections(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	changes := []app.ExtraDHCPOptionChange{
		dhcpOption("bootfile-name", "pxelinux.0", 0),
		dhcpOption("bootfile-name", "bootx64.efi", 6),
		{Name: "ignored-null"},
		dhcpOption("router", "", 4),
	}
	created, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		Name: "pxe", ExtraDHCPOptions: changes,
	})
	require.NoError(t, err)
	expected := []domain.ExtraDHCPOption{
		{Name: "bootfile-name", Value: "pxelinux.0", IPVersion: 4},
		{Name: "bootfile-name", Value: "bootx64.efi", IPVersion: 6},
		{Name: "router", Value: "", IPVersion: 4},
	}
	assert.Equal(t, expected, created.ExtraDHCPOptions)
	*changes[0].Value = "mutated-input"
	created.ExtraDHCPOptions[0].Value = "mutated-output"
	bound, err := service.BindPort("owner", created.ID, "device", "compute:nova")
	require.NoError(t, err)
	assert.Equal(t, expected, bound.ExtraDHCPOptions)
	for _, projection := range []string{"get", "list", "page", "device"} {
		t.Run(projection, func(t *testing.T) {
			var port domain.Port
			switch projection {
			case "get":
				port, err = service.GetPort("owner", created.ID)
				require.NoError(t, err)
			case "list":
				ports := service.ListPorts("owner", app.PortListFilter{})
				require.Len(t, ports, 1)
				port = ports[0]
			case "page":
				page, err := service.ListPortsPage("owner", app.PortListFilter{}, app.PortPageOptions{})
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				port = page.Items[0]
			case "device":
				ports := service.DevicePorts("owner", "device")
				require.Len(t, ports, 1)
				port = ports[0]
			}
			assert.Equal(t, expected, port.ExtraDHCPOptions)
			port.ExtraDHCPOptions[0].Value = "mutated-snapshot"
			current, err := service.GetPort("owner", created.ID)
			require.NoError(t, err)
			assert.Equal(t, expected, current.ExtraDHCPOptions)
		})
	}
}

func TestPortExtraDHCPOptionsMergeDeleteNoOpsAndRevisions(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	service.WithClock(func() time.Time { return now })
	created, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "old", 4)},
	})
	require.NoError(t, err)
	now = now.Add(time.Minute)
	for _, options := range [][]app.ExtraDHCPOptionChange{
		nil, {}, {dhcpOption("bootfile-name", "old", 0)}, {{Name: "missing", IPVersion: 4}},
	} {
		unchanged, err := service.UpdatePort("owner", created.ID, app.PortUpdate{ExtraDHCPOptions: options})
		require.NoError(t, err)
		assert.Equal(t, created, unchanged)
	}

	updated, err := service.UpdatePort("owner", created.ID, app.PortUpdate{
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "new", 4), dhcpOption("bootfile-name", "v6", 6),
			dhcpOption("Bootfile-name", "case-sensitive", 4),
		},
	})
	require.NoError(t, err)
	assert.Equal(t, created.RevisionNumber+1, updated.RevisionNumber)
	assert.Equal(t, now, updated.UpdatedAt)
	assert.Equal(t, []domain.ExtraDHCPOption{
		{Name: "bootfile-name", Value: "new", IPVersion: 4},
		{Name: "bootfile-name", Value: "v6", IPVersion: 6},
		{Name: "Bootfile-name", Value: "case-sensitive", IPVersion: 4},
	}, updated.ExtraDHCPOptions)
	now = now.Add(time.Minute)
	removed, err := service.UpdatePort("owner", created.ID, app.PortUpdate{
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{{Name: "bootfile-name", IPVersion: 4}},
	})
	require.NoError(t, err)
	assert.Equal(t, updated.RevisionNumber+1, removed.RevisionNumber)
	assert.Equal(t, updated.ExtraDHCPOptions[1:], removed.ExtraDHCPOptions)
	assert.Equal(t, created.ID, removed.ID)
	assert.Equal(t, created.MACAddress, removed.MACAddress)
	assert.Equal(t, created.CreatedAt, removed.CreatedAt)
}

func TestPortExtraDHCPOptionsDuplicateCreatePreservesDefaultButNoPortOrLease(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/29"),
	})
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "fresh"))
	require.NoError(t, err)
	beforeIDs := *generated
	_, err = service.CreatePortWithRequest("fresh", fixtureID(1000), app.PortCreate{
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "first", 0), dhcpOption("bootfile-name", "second", 4),
		},
	})
	require.ErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	var duplicate *app.ExtraDHCPOptionDuplicateError
	require.ErrorAs(t, err, &duplicate)
	assert.Equal(t, "bootfile-name", duplicate.Name)
	assert.Equal(t, 4, duplicate.IPVersion)
	assert.Equal(t, beforeIDs+5, *generated, "only the default group's IDs were allocated")
	assert.Zero(t, service.QuotaDetails("fresh").Used.Port)
	assert.Equal(t, 1, service.QuotaDetails("fresh").Used.SecurityGroup)
	assert.Equal(t, 4, service.QuotaDetails("fresh").Used.SecurityGroupRule)
	created, err := service.CreatePort("fresh", fixtureID(1000), "retry", false, nil)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.42.0.2"), created.FixedIP)
}

func TestPortExtraDHCPOptionsFailedMetadataUpdatePreservesBindingAndIP(t *testing.T) {
	service, alpha, _, _ := newPortListFaultFixture(t)
	beforeQuota := service.QuotaDetails("owner")
	invalidIP := netip.MustParseAddr("192.0.2.123")
	_, err := service.UpdatePort("owner", alpha.ID, app.PortUpdate{
		FixedIPs:         &app.PortFixedIPUpdate{Address: invalidIP},
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "must-not-apply", 4)},
	})
	require.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork)
	current, err := service.GetPort("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
}

// The native updater iterates a fixed initial object snapshot, while inserts
// and deletes flush inside the surrounding port transaction.
func TestPortExtraDHCPOptionsRepeatedUpdatesUseInitialSnapshot(t *testing.T) {
	for _, test := range []struct {
		name      string
		existing  bool
		changes   []app.ExtraDHCPOptionChange
		want      []domain.ExtraDHCPOption
		wantError error
	}{
		{name: "new key twice conflicts", changes: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "a", 0), dhcpOption("bootfile-name", "b", 4),
		}, wantError: app.ErrExtraDHCPOptionDuplicate},
		{name: "new key then null remains", changes: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "a", 0), {Name: "bootfile-name", IPVersion: 4},
		}, want: []domain.ExtraDHCPOption{{Name: "bootfile-name", Value: "a", IPVersion: 4}}},
		{name: "missing null then set inserts", changes: []app.ExtraDHCPOptionChange{
			{Name: "bootfile-name", IPVersion: 4}, dhcpOption("bootfile-name", "a", 4),
		}, want: []domain.ExtraDHCPOption{{Name: "bootfile-name", Value: "a", IPVersion: 4}}},
		{name: "existing sequential values", existing: true, changes: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "b", 0), dhcpOption("bootfile-name", "c", 4),
		}, want: []domain.ExtraDHCPOption{{Name: "bootfile-name", Value: "c", IPVersion: 4}}},
		{name: "existing return to original still writes", existing: true, changes: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "b", 0), dhcpOption("bootfile-name", "a", 4),
		}, want: []domain.ExtraDHCPOption{{Name: "bootfile-name", Value: "a", IPVersion: 4}}},
		{name: "delete then equal stays deleted", existing: true, changes: []app.ExtraDHCPOptionChange{
			{Name: "bootfile-name"}, dhcpOption("bootfile-name", "a", 4),
		}, want: []domain.ExtraDHCPOption{}},
		{name: "delete then changed rolls back", existing: true, changes: []app.ExtraDHCPOptionChange{
			{Name: "bootfile-name"}, dhcpOption("bootfile-name", "b", 4),
		}, wantError: app.ErrExtraDHCPOptionNotFound},
		{name: "delete twice rolls back", existing: true, changes: []app.ExtraDHCPOptionChange{
			{Name: "bootfile-name"}, {Name: "bootfile-name", IPVersion: 4},
		}, wantError: app.ErrExtraDHCPOptionNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			request := app.PortCreate{}
			if test.existing {
				request.ExtraDHCPOptions = []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "a", 4)}
			}
			before, err := service.CreatePortWithRequest("owner", fixtureID(1000), request)
			require.NoError(t, err)
			beforeIDs := *generated
			beforeQuota := service.QuotaDetails("owner")
			updated, err := service.UpdatePort("owner", before.ID, app.PortUpdate{ExtraDHCPOptions: test.changes})
			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				current, err := service.GetPort("owner", before.ID)
				require.NoError(t, err)
				assert.Equal(t, before, current)
			} else {
				require.NoError(t, err)
				assert.Equal(t, test.want, updated.ExtraDHCPOptions)
				assert.Equal(t, before.RevisionNumber+1, updated.RevisionNumber)
			}
			assert.Equal(t, beforeIDs, *generated)
			assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
		})
	}
}

func TestPortExtraDHCPOptionsCreateIPExhaustionPrecedesDuplicateRows(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/30"),
	})
	require.NoError(t, err)
	first, err := service.CreatePort("owner", fixtureID(1000), "only-address", false, nil)
	require.NoError(t, err)
	beforeIDs := *generated
	beforeQuota := service.QuotaDetails("owner")
	request := app.PortCreate{ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
		dhcpOption("bootfile-name", "first", 0), dhcpOption("bootfile-name", "second", 4),
	}}

	_, err = service.CreatePortWithRequest("owner", fixtureID(1000), request)
	assert.ErrorIs(t, err, app.ErrPortIPExhausted)
	assert.NotErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
	current, err := service.GetPort("owner", first.ID)
	require.NoError(t, err)
	assert.Equal(t, first, current)

	require.NoError(t, service.DeletePort("owner", first.ID))
	_, err = service.CreatePortWithRequest("owner", fixtureID(1000), request)
	assert.ErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	retry, err := service.CreatePort("owner", fixtureID(1000), "retry", false, nil)
	require.NoError(t, err)
	assert.Equal(t, first.FixedIP, retry.FixedIP)
}

// ML2 updates core port data, address pairs and security groups before invoking
// its extra-DHCP-options updater inside the same writer transaction.
func TestPortExtraDHCPOptionsUpdateCoreFailurePrecedesDuplicateRows(t *testing.T) {
	service, alpha, _, _ := newPortListFaultFixture(t)
	name := "must-not-commit"
	_, err := service.UpdatePort("owner", alpha.ID, app.PortUpdate{
		Name:     &name,
		FixedIPs: &app.PortFixedIPUpdate{Address: netip.MustParseAddr("192.0.2.123")},
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "first", 0), dhcpOption("bootfile-name", "second", 4),
		},
	})
	require.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork)
	assert.NotErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
	current, err := service.GetPort("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
}
