package dns_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/dns"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

type sandbox struct {
	*dns.Service
	t     *testing.T
	clock time.Time
}

// noFloatingIPs is a Networking service that nobody uses.
type noFloatingIPs struct{}

func (noFloatingIPs) Region() string                         { return "RegionOne" }
func (noFloatingIPs) FloatingIPs(string) []domain.FloatingIP { return nil }
func (noFloatingIPs) AllFloatingIPs() []domain.FloatingIP    { return nil }

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	box := &sandbox{t: t, clock: time.Unix(1700000000, 0)}
	created := 0
	service, err := dns.New(noFloatingIPs{}, func() time.Time { return box.clock }, func() string {
		created++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", created)
	}, func(n int) int { return n / 2 })
	require.NoError(t, err)
	box.Service = service
	return box
}

func project(id string, roles ...string) dns.Caller {
	return dns.Caller{Credentials: policy.Credentials{UserID: "user-" + id, ProjectID: id, Roles: roles}}
}

func member(id string) dns.Caller { return project(id, "member", "reader") }

func object(members ...any) *dns.Object {
	body := &dns.Object{}
	for i := 0; i < len(members); i += 2 {
		body.Set(members[i].(string), members[i+1])
	}
	return body
}

func (b *sandbox) zone(caller dns.Caller, name string) domain.Zone {
	b.t.Helper()
	zone, err := b.CreateZone(caller, object("name", name, "email", "admin@example.com"))
	require.NoError(b.t, err)
	return zone
}

func (b *sandbox) recordSet(caller dns.Caller, zoneID, name, kind string, records ...any) domain.RecordSet {
	b.t.Helper()
	set, err := b.CreateRecordSet(caller, zoneID, object("name", name, "type", kind, "records", records))
	require.NoError(b.t, err)
	return set
}

func (b *sandbox) soa(caller dns.Caller, zoneID string) domain.RecordSet {
	b.t.Helper()
	page, err := b.ListRecordSets(caller, zoneID, dns.ListQuery{Limit: 1, Filters: map[string]string{"type": "SOA"}})
	require.NoError(b.t, err)
	require.Len(b.t, page.Items, 1)
	return page.Items[0]
}

func requireKind(t *testing.T, err error, kind dns.Kind, message string) {
	t.Helper()
	var refusal *dns.Error
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, kind, refusal.Kind)
	assert.Equal(t, message, refusal.Message)
}

func TestRecordChangeMovesTheSerialOnceApplied(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	zone := box.zone(owner, "example.com.")
	box.SetHoldChanges(true)
	box.clock = box.clock.Add(time.Hour)

	set := box.recordSet(owner, zone.ID, "www.example.com.", "A", "192.0.2.1")
	held, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)
	require.NoError(t, box.CompleteChange(zone.ID))
	applied, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)
	set, err = box.GetRecordSet(owner, zone.ID, set.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.StatusPending, held.Status)
	assert.Equal(t, domain.ActionUpdate, held.Action)
	assert.EqualValues(t, 1700000000, held.Serial)
	assert.Equal(t, domain.StatusActive, applied.Status)
	assert.EqualValues(t, 1700003600, applied.Serial)
	assert.Equal(t, domain.StatusActive, set.Status())
	assert.Equal(t, "ns1.example.org. admin.example.com. 1700003600 3550 600 86400 3600",
		box.soa(owner, zone.ID).Records[0].Data)
}

func TestFailedChangeKeepsItsActionUntilALaterSuccess(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	box.SetHoldChanges(true)
	zone := box.zone(owner, "example.com.")

	require.NoError(t, box.FailChange(zone.ID))
	failed, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)
	repeated := box.FailChange(zone.ID)
	require.NoError(t, box.CompleteChange(zone.ID))
	recovered, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.StatusError, failed.Status)
	assert.Equal(t, domain.ActionCreate, failed.Action)
	assert.ErrorIs(t, repeated, dns.ErrNoPendingChange)
	assert.Equal(t, domain.StatusActive, recovered.Status)
	assert.Equal(t, domain.ActionNone, recovered.Action)
	assert.ErrorIs(t, box.CompleteChange(zone.ID), dns.ErrNoPendingChange)
	assert.ErrorIs(t, box.CompleteChange("missing"), dns.ErrZoneNotFound)
}

func TestHeldDeletionKeepsTheZoneReadableButFrozen(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	zone := box.zone(owner, "example.com.")
	box.SetHoldChanges(true)

	deleted, err := box.DeleteZone(owner, zone.ID)
	require.NoError(t, err)
	_, readErr := box.GetZone(owner, zone.ID)
	_, updateErr := box.UpdateZone(owner, zone.ID, object("ttl", json.Number("60")))
	failErr := box.FailChange(zone.ID)
	require.NoError(t, box.CompleteChange(zone.ID))
	_, goneErr := box.GetZone(owner, zone.ID)

	assert.Equal(t, domain.ActionDelete, deleted.Action)
	assert.Equal(t, domain.StatusPending, deleted.Status)
	require.NoError(t, readErr)
	requireKind(t, updateErr, dns.KindBadRequest, "Can not update a deleting zone")
	assert.ErrorIs(t, failErr, dns.ErrNoPendingChange)
	requireKind(t, goneErr, dns.KindZoneNotFound, "Could not find Zone")
}

func TestZoneUpdateMovesTheSerialOnlyForServedProperties(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	zone := box.zone(owner, "example.com.")
	box.clock = box.clock.Add(time.Minute)

	described, err := box.UpdateZone(owner, zone.ID, object("description", "for tests"))
	require.NoError(t, err)
	unchanged, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)
	updated, err := box.UpdateZone(owner, zone.ID, object("ttl", json.Number("60")))
	require.NoError(t, err)
	applied, err := box.GetZone(owner, zone.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.StatusActive, described.Status)
	assert.EqualValues(t, 1700000000, unchanged.Serial)
	assert.Equal(t, domain.StatusPending, updated.Status)
	assert.Equal(t, domain.ActionUpdate, updated.Action)
	assert.EqualValues(t, 1700000060, applied.Serial)
}

func TestZonesOfDifferentProjectsMayNotOverlap(t *testing.T) {
	box, first, second := newSandbox(t), member("one"), member("two")
	box.zone(first, "b.example.com.")
	create := func(caller dns.Caller, name string) error {
		_, err := box.CreateZone(caller, object("name", name, "email", "admin@example.com"))
		return err
	}

	requireKind(t, create(second, "B.example.com."), dns.KindDuplicateZone,
		"Zone already exists, owned by a different tenant")
	requireKind(t, create(second, "a.b.example.com."), dns.KindIllegalChild,
		"Unable to create subzone in another tenants zone")
	requireKind(t, create(second, "example.com."), dns.KindIllegalParent,
		"Unable to create zone because another tenant owns a subzone of the zone")
	requireKind(t, create(first, "b.example.com."), dns.KindDuplicateZone, "Duplicate Zone")
	requireKind(t, create(first, "com."), dns.KindInvalidZoneName, "More than one label is required")
}

func TestParentZoneAdoptsExistingChildren(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	child := box.zone(owner, "sub.example.com.")
	parent := box.zone(owner, "example.com.")

	_, deleteErr := box.DeleteZone(owner, parent.ID)
	_, placeErr := box.CreateRecordSet(owner, parent.ID, object(
		"name", "www.sub.example.com.", "type", "A", "records", []any{"192.0.2.1"}))
	_, err := box.DeleteZone(owner, child.ID)
	require.NoError(t, err)
	_, err = box.DeleteZone(owner, parent.ID)

	requireKind(t, deleteErr, dns.KindZoneHasSubzone, "Please delete any subzones before deleting this zone")
	requireKind(t, placeErr, dns.KindInvalidRecordSetLocation,
		"RecordSet belongs in a child zone: sub.example.com.")
	assert.NoError(t, err)
}

func TestCNAMEStandsAlone(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	zone := box.zone(owner, "example.com.")
	box.recordSet(owner, zone.ID, "www.example.com.", "A", "192.0.2.1")
	create := func(name string, records ...any) error {
		_, err := box.CreateRecordSet(owner, zone.ID, object("name", name, "type", "CNAME", "records", records))
		return err
	}

	requireKind(t, create("example.com.", "a.example.com."), dns.KindInvalidRecordSetLocation,
		"CNAME recordsets may not be created at the zone apex")
	requireKind(t, create("www.example.com.", "a.example.com."), dns.KindInvalidRecordSetLocation,
		"CNAME recordsets may not share a name with any other records")
	requireKind(t, create("two.example.com.", "a.example.com.", "b.example.com."), dns.KindBadRequest,
		"CNAME recordsets may not have more than 1 record")
}

func TestRecordQuotasCountOnlyClientRecords(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	zone := box.zone(owner, "example.com.")
	admin := project("one", "admin", "member", "reader")
	_, err := box.SetQuotas(admin, "one", object(
		"zone_records", json.Number("2"), "recordset_records", json.Number("2"), "zones", json.Number("1")))
	require.NoError(t, err)

	set := box.recordSet(owner, zone.ID, "a.example.com.", "A", "192.0.2.1", "192.0.2.2", "192.0.2.2")
	_, zoneErr := box.CreateZone(owner, object("name", "example.net.", "email", "admin@example.com"))
	_, recordErr := box.CreateRecordSet(owner, zone.ID,
		object("name", "b.example.com.", "type", "A", "records", []any{"192.0.2.3"}))
	_, replaceErr := box.UpdateRecordSet(owner, zone.ID, set.ID, object("records", []any{"192.0.2.3", "192.0.2.4"}))

	assert.Len(t, set.Records, 2)
	requireKind(t, zoneErr, dns.KindOverQuota, "Quota exceeded for zones.")
	requireKind(t, recordErr, dns.KindOverQuota, "Quota exceeded for zone_records.")
	assert.NoError(t, replaceErr)
}

func TestTargetedTransferMovesTheZone(t *testing.T) {
	box, giver, taker := newSandbox(t), member("one"), member("two")
	zone := box.zone(giver, "example.com.")
	request, err := box.CreateTransferRequest(giver, zone.ID, object("target_project_id", "two"))
	require.NoError(t, err)
	accept := func(caller dns.Caller, key string) error {
		_, err := box.AcceptTransfer(caller, object("key", key, "zone_transfer_request_id", request.ID))
		return err
	}

	strangerErr := accept(member("three"), request.Key)
	keyErr := accept(taker, "WRONG")
	require.NoError(t, accept(taker, request.Key))
	_, giverErr := box.GetZone(giver, zone.ID)
	moved, err := box.GetZone(taker, zone.ID)
	require.NoError(t, err)

	assert.Len(t, request.Key, 8)
	assert.False(t, box.SeesTransferDetail(taker, request))
	requireKind(t, strangerErr, dns.KindForbidden, "")
	requireKind(t, keyErr, dns.KindInvalidKey, "Key does not match stored key for request")
	requireKind(t, giverErr, dns.KindZoneNotFound, "Could not find Zone")
	assert.Equal(t, "two", moved.ProjectID)
	assert.Equal(t, "two", box.soa(taker, zone.ID).ProjectID)
	requireKind(t, accept(taker, request.Key), dns.KindInvalidTransfer, "Zone Transfer Request has been used")
}

func TestReadersCannotChangeZones(t *testing.T) {
	box, reader := newSandbox(t), project("one", "reader")
	zone := box.zone(member("one"), "example.com.")

	_, readErr := box.GetZone(reader, zone.ID)
	_, updateErr := box.UpdateZone(reader, zone.ID, object("ttl", json.Number("60")))
	_, deleteErr := box.DeleteZone(reader, zone.ID)
	_, optionErr := box.Caller(reader.Credentials, dns.Options{AllProjects: true})

	assert.NoError(t, readErr)
	requireKind(t, updateErr, dns.KindForbidden, "")
	requireKind(t, deleteErr, dns.KindForbidden, "")
	requireKind(t, optionErr, dns.KindForbidden, "")
}

func TestListsFilterSortAndPage(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	for _, name := range []string{"c.example.", "a.example.", "b.example.", "other.test."} {
		box.zone(owner, name)
	}
	query := dns.ListQuery{Limit: 2, SortKey: "name", Filters: map[string]string{"name": "%.example."}}

	first, err := box.ListZones(owner, query)
	require.NoError(t, err)
	require.Len(t, first.Items, 2)
	query.Marker = &first.Items[1].ID
	second, err := box.ListZones(owner, query)
	require.NoError(t, err)
	unknown := "ffffffff-0000-4000-8000-000000000000"
	query.Marker = &unknown
	_, markerErr := box.ListZones(owner, query)

	assert.Equal(t, 3, first.Total)
	assert.Equal(t, "a.example.", first.Items[0].Name)
	assert.Equal(t, "b.example.", first.Items[1].Name)
	require.Len(t, second.Items, 1)
	assert.Equal(t, "c.example.", second.Items[0].Name)
	requireKind(t, markerErr, dns.KindMarkerNotFound, "Marker None could not be found")
}
