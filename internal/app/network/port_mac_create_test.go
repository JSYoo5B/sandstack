package network_test

import (
	"net/netip"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPortCreateCustomMACPersistsAndSuppliesOmittedAddressPairMAC(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	mac := "fa:16:3e:01:02:03"
	pairs := []domain.AddressPair{{IPAddress: "192.0.2.7"}}
	created, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		MACAddress: &mac, Security: app.PortSecurity{AllowedAddressPairs: &pairs},
	})
	require.NoError(t, err)
	assert.Equal(t, mac, created.MACAddress)
	assert.Equal(t, []domain.AddressPair{{IPAddress: "192.0.2.7", MACAddress: mac}}, created.AllowedAddressPairs)
	mac = "fa:16:3e:ff:ff:ff"
	bound, err := service.BindPort("owner", created.ID, "device", "compute:nova")
	require.NoError(t, err)
	current, err := service.GetPort("owner", created.ID)
	require.NoError(t, err)
	assert.Equal(t, bound, current)
	assert.Equal(t, "fa:16:3e:01:02:03", current.MACAddress)
	assert.Equal(t, []domain.Port{bound}, service.ListPorts("owner", app.PortListFilter{}))
	assert.Equal(t, []domain.Port{bound}, service.DevicePorts("owner", "device"))
}

func TestPortCreateOmittedAndNullMACGenerateButSharedFieldPresenceIsForbidden(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	empty := ""
	omitted, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{})
	require.NoError(t, err)
	regenerated, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &empty})
	require.NoError(t, err)
	assert.NotEmpty(t, omitted.MACAddress)
	assert.NotEmpty(t, regenerated.MACAddress)
	assert.NotEqual(t, omitted.MACAddress, regenerated.MACAddress)
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "target"))
	require.NoError(t, err)
	custom := "fa:16:3e:01:02:03"
	for _, requested := range []*string{&empty, &custom} {
		_, err = service.CreatePortWithRequest("target", fixtureID(1000), app.PortCreate{MACAddress: requested})
		assert.ErrorIs(t, err, app.ErrPortMACAddressForbidden)
		assert.Zero(t, service.QuotaDetails("target").Used.SecurityGroup,
			"field policy rejection precedes default-group creation")
	}
	_, err = service.CreatePortWithRequest("target", "missing", app.PortCreate{MACAddress: &custom})
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	limit := 0
	require.NoError(t, service.SetPortQuota("target", &limit))
	_, err = service.CreatePortWithRequest("target", fixtureID(1000), app.PortCreate{MACAddress: &custom})
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	require.NoError(t, service.SetPortQuota("target", nil))
	_, err = service.CreatePort("target", fixtureID(1000), "omitted-allowed", false, nil)
	require.NoError(t, err)
}

func TestPortCreateCustomMACUniquenessIsNetworkWideAndDeletionFreesIt(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "target"))
	require.NoError(t, err)
	foreign, err := service.CreatePort("target", fixtureID(1000), "foreign-owned", false, nil)
	require.NoError(t, err)
	mac := foreign.MACAddress
	beforeIDs := *generated
	_, err = service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &mac})
	require.ErrorIs(t, err, app.ErrPortMACAddressInUse)
	var duplicate *app.PortMACAddressInUseError
	require.ErrorAs(t, err, &duplicate)
	assert.Equal(t, mac, duplicate.MACAddress)
	assert.Equal(t, fixtureID(1000), duplicate.NetworkID)
	assert.Equal(t, beforeIDs, *generated)
	otherNetwork, err := service.Create("owner", "other-network", false)
	require.NoError(t, err)
	other, err := service.CreatePortWithRequest("owner", otherNetwork.ID, app.PortCreate{MACAddress: &mac})
	require.NoError(t, err, "the same MAC may exist on a different network")
	assert.Equal(t, mac, other.MACAddress)
	require.NoError(t, service.DeletePort("target", foreign.ID))
	reused, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &mac})
	require.NoError(t, err)
	assert.Equal(t, mac, reused.MACAddress)
}

func TestPortCreateMACDuplicatePrecedesIPAMSecurityGroupsAndDHCPOptions(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/30"),
	})
	require.NoError(t, err)
	mac := "fa:16:3e:01:02:03"
	first, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &mac})
	require.NoError(t, err)
	beforeIDs := *generated
	beforeUsage := service.QuotaDetails("owner")
	missingGroups := []string{"missing"}
	disabled := false
	_, err = service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		MACAddress: &mac, SecurityGroups: &missingGroups, Security: app.PortSecurity{Enabled: &disabled},
		ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
			dhcpOption("bootfile-name", "first", 0), dhcpOption("bootfile-name", "second", 4),
		},
	})
	assert.ErrorIs(t, err, app.ErrPortMACAddressInUse)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeUsage, service.QuotaDetails("owner"))
	require.NoError(t, service.DeletePort("owner", first.ID))
	retry, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &mac})
	require.NoError(t, err)
	assert.Equal(t, first.FixedIP, retry.FixedIP)
}

func TestPortCreateDuplicateServiceMACKeepsImplicitDefaultButNoPortOrLease(t *testing.T) {
	_, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	floating, err := service.CreateFloatingIP("owner", app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	internal, err := service.GetPort("", floating.FloatingPortID)
	require.NoError(t, err)
	require.Zero(t, service.QuotaDetails("admin").Used.SecurityGroup)
	mac := internal.MACAddress
	disabled := false
	_, err = service.CreatePortWithRequest("admin", external.ID, app.PortCreate{
		MACAddress: &mac, Security: app.PortSecurity{Enabled: &disabled},
	})
	assert.ErrorIs(t, err, app.ErrPortMACAddressInUse)
	assert.Equal(t, 1, service.QuotaDetails("admin").Used.SecurityGroup)
	assert.Equal(t, 4, service.QuotaDetails("admin").Used.SecurityGroupRule)
	assert.Zero(t, service.QuotaDetails("admin").Used.Port)
	assert.Equal(t, 1, service.QuotaDetails("").Used.Port)
	current, err := service.GetPort("", internal.ID)
	require.NoError(t, err)
	assert.Equal(t, internal, current)
	mac = "fa:16:3e:01:02:03"
	created, err := service.CreatePortWithRequest("admin", external.ID, app.PortCreate{MACAddress: &mac})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("203.0.113.3"), created.FixedIP)
}

func generatedMACForID(t *testing.T, id string) string {
	t.Helper()
	service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string { return id })
	port, err := service.CreatePort("owner", fixtureID(1000), "reference", false, nil)
	require.NoError(t, err)
	return port.MACAddress
}

func TestPortCreateCustomMACDoesNotConstrainUnusedDerivedMAC(t *testing.T) {
	derivedID := fixtureID(21000)
	derivedMAC := generatedMACForID(t, derivedID)
	for _, customSecond := range []bool{true, false} {
		t.Run(map[bool]string{true: "custom-uses-ID", false: "generated-skips-ID"}[customSecond], func(t *testing.T) {
			ids := []string{fixtureID(20000), derivedID, fixtureID(22000)}
			index := 0
			service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string {
				if index == len(ids) {
					return ""
				}
				id := ids[index]
				index++
				return id
			})
			_, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{MACAddress: &derivedMAC})
			require.NoError(t, err)
			request := app.PortCreate{}
			customMAC := "fa:16:3e:01:02:03"
			if customSecond {
				request.MACAddress = &customMAC
			}
			second, err := service.CreatePortWithRequest("owner", fixtureID(1000), request)
			require.NoError(t, err)
			if customSecond {
				assert.Equal(t, derivedID, second.ID)
				assert.Equal(t, customMAC, second.MACAddress)
			} else {
				assert.Equal(t, fixtureID(22000), second.ID)
				assert.NotEqual(t, derivedMAC, second.MACAddress)
			}
		})
	}
}

func TestPortCreateIPAMFailurePrecedesSecurityGroupValidationForAnyMACMode(t *testing.T) {
	for _, mode := range []string{"custom", "omitted"} {
		t.Run(mode, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
				CIDR: netip.MustParsePrefix("10.42.0.0/30"),
			})
			require.NoError(t, err)
			first, err := service.CreatePort("owner", fixtureID(1000), "only-lease", false, nil)
			require.NoError(t, err)
			missingGroups := []string{"missing"}
			request := app.PortCreate{SecurityGroups: &missingGroups}
			if mode == "custom" {
				mac := "fa:16:3e:01:02:03"
				request.MACAddress = &mac
			}
			beforeIDs := *generated
			beforeUsage := service.QuotaDetails("owner")

			_, err = service.CreatePortWithRequest("owner", fixtureID(1000), request)
			assert.ErrorIs(t, err, app.ErrPortIPExhausted)
			assert.NotErrorIs(t, err, app.ErrSecurityGroupNotFound)
			assert.Equal(t, beforeIDs, *generated)
			assert.Equal(t, beforeUsage, service.QuotaDetails("owner"))
			current, err := service.GetPort("owner", first.ID)
			require.NoError(t, err)
			assert.Equal(t, first, current)

			require.NoError(t, service.DeletePort("owner", first.ID))
			_, err = service.CreatePortWithRequest("owner", fixtureID(1000), request)
			assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
			retry, err := service.CreatePort("owner", fixtureID(1000), "retry", false, nil)
			require.NoError(t, err)
			assert.Equal(t, first.FixedIP, retry.FixedIP)
		})
	}
}

func TestPortCreateOmittedMACRetainsDefaultGroupOnLatePluginFailure(t *testing.T) {
	for _, failure := range []string{"ipam", "port-security"} {
		t.Run(failure, func(t *testing.T) {
			cidr := "203.0.113.0/29"
			if failure == "ipam" {
				cidr = "203.0.113.0/30"
			}
			_, external, _, service := newExternalNetworkFixture(cidr)
			_, err := service.CreateFloatingIP("owner", app.FloatingIPCreate{NetworkID: external.ID})
			require.NoError(t, err)
			require.Zero(t, service.QuotaDetails("admin").Used.SecurityGroup)
			disabled := false
			groups := []string{}
			if failure == "port-security" {
				groups = []string{"missing"}
			}
			_, err = service.CreatePortWithRequest("admin", external.ID, app.PortCreate{
				Security: app.PortSecurity{Enabled: &disabled}, SecurityGroups: &groups,
			})
			if failure == "ipam" {
				assert.ErrorIs(t, err, app.ErrPortIPExhausted)
			} else {
				assert.ErrorIs(t, err, app.ErrPortSecurityRequired)
			}
			assert.Equal(t, 1, service.QuotaDetails("admin").Used.SecurityGroup)
			assert.Equal(t, 4, service.QuotaDetails("admin").Used.SecurityGroupRule)
			assert.Zero(t, service.QuotaDetails("admin").Used.Port)
			if failure == "port-security" {
				retry, err := service.CreatePort("admin", external.ID, "retry", false, nil)
				require.NoError(t, err)
				assert.Equal(t, netip.MustParseAddr("203.0.113.3"), retry.FixedIP)
			}
		})
	}
}

func TestPortCreateResolvedAddressPairDuplicatePrecedesDHCPConflict(t *testing.T) {
	for _, mode := range []string{"custom", "generated"} {
		t.Run(mode, func(t *testing.T) {
			id := fixtureID(21000)
			mac := "fa:16:3e:01:02:03"
			if mode == "generated" {
				mac = generatedMACForID(t, id)
			}
			service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string { return id })
			pairs := []domain.AddressPair{
				{IPAddress: "192.0.2.7"}, {IPAddress: "192.0.2.7", MACAddress: mac},
			}
			request := app.PortCreate{
				Security: app.PortSecurity{AllowedAddressPairs: &pairs},
				ExtraDHCPOptions: []app.ExtraDHCPOptionChange{
					dhcpOption("bootfile-name", "first", 0), dhcpOption("bootfile-name", "second", 4),
				},
			}
			if mode == "custom" {
				request.MACAddress = &mac
			}
			beforeUsage := service.QuotaDetails("owner")

			_, err := service.CreatePortWithRequest("owner", fixtureID(1000), request)
			require.ErrorIs(t, err, app.ErrDuplicateAddressPair)
			assert.NotErrorIs(t, err, app.ErrExtraDHCPOptionDuplicate)
			var duplicate *app.DuplicateAddressPairError
			require.ErrorAs(t, err, &duplicate)
			assert.Equal(t, domain.AddressPair{IPAddress: "192.0.2.7", MACAddress: mac}, duplicate.Pair)
			assert.Equal(t, beforeUsage, service.QuotaDetails("owner"))
			assert.Empty(t, service.ListPorts("owner", app.PortListFilter{}))
		})
	}
}
