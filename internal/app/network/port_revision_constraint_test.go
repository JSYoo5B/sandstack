package network_test

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPortRevisionConstraintRejectsStaleFutureNegativeAndUnboundedValues(t *testing.T) {
	service, original, _, _, generated := newMACUpdateFixture(t)
	beforeIDs, beforeQuota := *generated, service.QuotaDetails("owner")
	name := "must-not-apply"
	for _, expected := range []string{
		strconv.Itoa(original.RevisionNumber - 1), strconv.Itoa(original.RevisionNumber + 1), "-1", strings.Repeat("9", 1000),
	} {
		_, err := service.UpdatePortWithMACAccess("owner", original.ID,
			app.PortUpdate{Name: &name, ExpectedRevision: &expected}, app.PortMACUpdateAccess{})
		require.ErrorIs(t, err, app.ErrPortRevisionConstraintFailed)
		var constraint *app.PortRevisionConstraintError
		require.ErrorAs(t, err, &constraint)
		assert.Equal(t, expected, constraint.Expected)
		assert.Equal(t, original.RevisionNumber, constraint.Current)
		current, err := service.GetPort("owner", original.ID)
		require.NoError(t, err)
		assert.Equal(t, original, current)
	}
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
	expected := strconv.Itoa(original.RevisionNumber)
	updated, err := service.UpdatePortWithMACAccess("owner", original.ID,
		app.PortUpdate{Name: &name, ExpectedRevision: &expected}, app.PortMACUpdateAccess{})
	require.NoError(t, err)
	assert.Equal(t, name, updated.Name)
	assert.Equal(t, original.RevisionNumber+1, updated.RevisionNumber)
}

// Each explicit scalar participates even when its value is unchanged. The
// native scalar CAS check is distinct from whether a write bumps the revision.
func TestPortRevisionConstraintExplicitSameValueScalarsStillCheck(t *testing.T) {
	for _, field := range []string{"name", "description", "admin-state", "mac"} {
		t.Run(field, func(t *testing.T) {
			service, original, _, now, _ := newMACUpdateFixture(t)
			if field == "admin-state" {
				down := false
				var err error
				original, err = service.UpdatePort("owner", original.ID, app.PortUpdate{AdminStateUp: &down})
				require.NoError(t, err)
			}
			*now = now.AddDate(0, 0, 1)
			changes := app.PortUpdate{}
			switch field {
			case "name":
				changes.Name = &original.Name
			case "description":
				changes.Description = &original.Description
			case "admin-state":
				up := !original.AdminDown
				changes.AdminStateUp = &up
			case "mac":
				changes.MACAddress = &original.MACAddress
			}
			stale := strconv.Itoa(original.RevisionNumber - 1)
			changes.ExpectedRevision = &stale
			_, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{Manager: true})
			assert.ErrorIs(t, err, app.ErrPortRevisionConstraintFailed)
			matching := strconv.Itoa(original.RevisionNumber)
			changes.ExpectedRevision = &matching
			unchanged, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{Manager: true})
			require.NoError(t, err)
			assert.Equal(t, original, unchanged)
		})
	}
}

func TestPortRevisionConstraintPrecedesLateGroupValidationAndUpdateFault(t *testing.T) {
	service, original, _, _, _ := newMACUpdateFixture(t)
	require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
	name, stale := "retry", strconv.Itoa(original.RevisionNumber-1)
	missing := []string{"missing"}
	changes := app.PortUpdate{Name: &name, SecurityGroups: &missing, ExpectedRevision: &stale}
	_, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortRevisionConstraintFailed)
	matching := strconv.Itoa(original.RevisionNumber)
	changes.ExpectedRevision = &matching
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	changes.SecurityGroups = nil
	_, err = service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{})
	assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable, "both earlier failures preserve the pending update outage")
	retry, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{})
	require.NoError(t, err)
	assert.Equal(t, original.RevisionNumber+1, retry.RevisionNumber)
	assert.Equal(t, name, retry.Name)
}

func TestPortRevisionConstraintMACDuplicateAndAuthorizationComeFirst(t *testing.T) {
	service, original, other, _, _ := newMACUpdateFixture(t)
	stale := strconv.Itoa(original.RevisionNumber - 1)
	_, err := service.UpdatePortWithMACAccess("owner", original.ID,
		app.PortUpdate{MACAddress: &other.MACAddress, ExpectedRevision: &stale}, app.PortMACUpdateAccess{Manager: true})
	assert.ErrorIs(t, err, app.ErrPortMACAddressInUse)
	_, err = service.UpdatePort("owner", original.ID,
		app.PortUpdate{MACAddress: &original.MACAddress, ExpectedRevision: &stale})
	assert.ErrorIs(t, err, app.ErrPortMACUpdateForbidden)
	name := "foreign"
	_, err = service.UpdatePortWithMACAccess("other", original.ID,
		app.PortUpdate{Name: &name, ExpectedRevision: &stale}, app.PortMACUpdateAccess{Admin: true})
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Equal(t, original, current)
}

func TestPortRevisionConstraintUnsupportedProfilesAreAtomicAndKeepPendingFault(t *testing.T) {
	for _, profile := range []string{"empty", "groups-only", "pairs-only", "dhcp-only", "fixed-ip-with-name"} {
		t.Run(profile, func(t *testing.T) {
			service, original, _, _, generated := newMACUpdateFixture(t)
			matching, name := strconv.Itoa(original.RevisionNumber), "must-not-apply"
			changes := app.PortUpdate{ExpectedRevision: &matching}
			switch profile {
			case "groups-only":
				changes.SecurityGroups = &[]string{}
			case "pairs-only":
				changes.AllowedAddressPairs = &[]domain.AddressPair{}
			case "dhcp-only":
				changes.ExtraDHCPOptions = []app.ExtraDHCPOptionChange{dhcpOption("bootfile-name", "pxe", 4)}
			case "fixed-ip-with-name":
				changes.Name = &name
				changes.FixedIPs = &[]app.FixedIPRequest{{Address: netip.MustParseAddr("10.42.0.4")}}
			}
			beforeIDs, beforeQuota := *generated, service.QuotaDetails("owner")
			require.NoError(t, service.SetPortUpdateUnavailable(original.ID, true))
			_, err := service.UpdatePortWithMACAccess("owner", original.ID, changes, app.PortMACUpdateAccess{})
			assert.ErrorIs(t, err, app.ErrUnsupportedPortRevisionConstraint)
			current, err := service.GetPort("owner", original.ID)
			require.NoError(t, err)
			assert.Equal(t, original, current)
			assert.Equal(t, beforeIDs, *generated)
			assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
			_, err = service.UpdatePortWithMACAccess("owner", original.ID,
				app.PortUpdate{Name: &original.Name, ExpectedRevision: &matching}, app.PortMACUpdateAccess{})
			assert.ErrorIs(t, err, app.ErrPortUpdateUnavailable)
		})
	}
}

func TestPortRevisionConstraintConcurrentUpdatesHaveOneWinner(t *testing.T) {
	service, original, _, _, _ := newMACUpdateFixture(t)
	expected := strconv.Itoa(original.RevisionNumber)
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, name := range []string{"first", "second"} {
		workers.Go(func() {
			_, err := service.UpdatePortWithMACAccess("owner", original.ID,
				app.PortUpdate{Name: &name, ExpectedRevision: &expected}, app.PortMACUpdateAccess{})
			results <- err
		})
	}
	workers.Wait()
	close(results)
	won, rejected := 0, 0
	for err := range results {
		if errors.Is(err, app.ErrPortRevisionConstraintFailed) {
			rejected++
			continue
		}
		require.NoError(t, err)
		won++
	}
	assert.Equal(t, 1, won)
	assert.Equal(t, 1, rejected)
	current, err := service.GetPort("owner", original.ID)
	require.NoError(t, err)
	assert.Contains(t, []string{"first", "second"}, current.Name)
	assert.Equal(t, original.RevisionNumber+1, current.RevisionNumber)
}
