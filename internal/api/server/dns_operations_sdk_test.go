package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/recordsets"
	transferaccept "github.com/gophercloud/gophercloud/v2/openstack/dns/v2/transfer/accept"
	transferrequest "github.com/gophercloud/gophercloud/v2/openstack/dns/v2/transfer/request"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/zones"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dnsClients returns clients of an owner, an administrator in a project of its
// own and a second project.
func dnsClients(t *testing.T) (owner, admin, other *gophercloud.ServiceClient, otherID string) {
	t.Helper()
	wire, _, otherID := newDNSPair(t)
	owner = dnsClient(t, authenticate(t, wire.instance))
	provider := authenticate(t, wire.instance)
	provider.SetToken(wire.admin().token)
	return owner, dnsClient(t, provider), dnsClient(t, authenticateSecond(t, wire.instance)), otherID
}

func createDNSZone(t *testing.T, client *gophercloud.ServiceClient, name string) *zones.Zone {
	t.Helper()
	zone, err := zones.Create(t.Context(), client, zones.CreateOpts{Name: name, Email: "admin@example.com"}).Extract()
	require.NoError(t, err)
	return zone
}

func TestGophercloudUpdatesAndListsZones(t *testing.T) {
	client, admin, other, otherID := dnsClients(t)
	first := createDNSZone(t, client, "a.example.")
	createDNSZone(t, client, "b.example.")
	createDNSZone(t, other, "c.example.")
	description := "renewed"

	changed, err := zones.Update(t.Context(), client, first.ID, zones.UpdateOpts{
		Email: "hostmaster@example.com", TTL: 900, Description: &description,
	}).Extract()
	require.NoError(t, err)
	updated, err := zones.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "PENDING", changed.Status)
	assert.Equal(t, "UPDATE", changed.Action)
	assert.Equal(t, "ACTIVE", updated.Status)
	assert.Equal(t, "hostmaster@example.com", updated.Email)
	assert.Equal(t, 900, updated.TTL)
	assert.Equal(t, description, updated.Description)
	assert.GreaterOrEqual(t, updated.Serial, first.Serial)
	assert.False(t, updated.UpdatedAt.IsZero())
	for filter, test := range map[string]struct {
		client *gophercloud.ServiceClient
		opts   zones.ListOpts
		want   []string
	}{
		"pages": {client, zones.ListOpts{Limit: 1, SortKey: "name", SortDir: "desc"},
			[]string{"b.example.", "a.example."}},
		"TTL":  {client, zones.ListOpts{TTL: 900}, []string{"a.example."}},
		"name": {client, zones.ListOpts{Name: "b*", Type: "PRIMARY", Status: "ACTIVE"}, []string{"b.example."}},
		"all projects": {admin, zones.ListOpts{AllProjects: true, SortKey: "name"},
			[]string{"a.example.", "b.example.", "c.example."}},
		"another project": {admin, zones.ListOpts{SudoTenantID: otherID}, []string{"c.example."}},
	} {
		assert.Equal(t, test.want, listedNames(t, zones.List(test.client, test.opts),
			zones.ExtractZones, func(z zones.Zone) string { return z.Name }), filter)
	}
}

func TestGophercloudReadsRecordSetsOfEveryZone(t *testing.T) {
	client, admin, other, _ := dnsClients(t)
	ids := map[string]*recordsets.RecordSet{}
	for name, address := range map[string]string{"a.example.": "192.0.2.1", "b.example.": "192.0.2.2"} {
		set, err := recordsets.Create(t.Context(), client, createDNSZone(t, client, name).ID, recordsets.CreateOpts{
			Name: "www." + name, Type: "A", Records: []string{address}, TTL: 60, Description: "web",
		}).Extract()
		require.NoError(t, err)
		ids[name] = set
	}
	created := ids["a.example."]

	shown, err := recordsets.Get(t.Context(), client, created.ZoneID, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "ACTIVE", shown.Status)
	assert.Equal(t, "NONE", shown.Action)
	assert.Equal(t, "a.example.", shown.ZoneName)
	assert.Equal(t, []string{"192.0.2.1"}, shown.Records)
	assert.Equal(t, 60, shown.TTL)
	assert.Equal(t, "web", shown.Description)
	assert.False(t, shown.CreatedAt.IsZero())
	for filter, test := range map[string]struct {
		opts recordsets.ListOpts
		want []string
	}{
		"pages": {recordsets.ListOpts{Type: "A", Limit: 1, SortKey: "name", SortDir: "asc"},
			[]string{"www.a.example.", "www.b.example."}},
		"data": {recordsets.ListOpts{Data: "192.0.2.2"}, []string{"www.b.example."}},
	} {
		assert.Equal(t, test.want, listedNames(t, recordsets.ListAll(client, test.opts),
			recordsets.ExtractRecordSets, func(s recordsets.RecordSet) string { return s.Name }), filter)
	}

	// The client offers a zone_id filter that Designate refuses.
	// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/controllers/common.py#L24-L28
	_, err = recordsets.ListAll(client, recordsets.ListOpts{ZoneID: created.ZoneID}).AllPages(t.Context())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	err = recordsets.DeleteWithOpts(t.Context(), other, created.ZoneID, created.ID,
		recordsets.DeleteOpts{AllProjects: true}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	require.NoError(t, recordsets.DeleteWithOpts(t.Context(), admin, created.ZoneID, created.ID,
		recordsets.DeleteOpts{AllProjects: true}).ExtractErr())
	requireNotFound(t, recordsets.Get(t.Context(), client, created.ZoneID, created.ID).Err)
}

func TestGophercloudManagesTransferRequestsAndAccepts(t *testing.T) {
	client, admin, other, otherID := dnsClients(t)
	zone, dropped := createDNSZone(t, client, "a.example."), createDNSZone(t, client, "b.example.")
	offer, err := transferrequest.Create(t.Context(), client, zone.ID, transferrequest.CreateOpts{}).Extract()
	require.NoError(t, err)
	unwanted, err := transferrequest.Create(t.Context(), client, dropped.ID, transferrequest.CreateOpts{}).Extract()
	require.NoError(t, err)

	changed, err := transferrequest.Update(t.Context(), client, offer.ID, transferrequest.UpdateOpts{
		TargetProjectID: otherID, Description: "yours",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, transferrequest.Delete(t.Context(), client, unwanted.ID).ExtractErr())
	requireNotFound(t, transferrequest.Get(t.Context(), client, unwanted.ID).Err)
	open := listedNames(t, transferrequest.List(client, transferrequest.ListOpts{Status: "ACTIVE"}),
		transferrequest.ExtractTransferRequests, func(r transferrequest.TransferRequest) string { return r.ID })
	accepted, err := transferaccept.Create(t.Context(), other, transferaccept.CreateOpts{
		Key: offer.Key, ZoneTransferRequestID: offer.ID,
	}).Extract()
	require.NoError(t, err)
	shown, err := transferaccept.Get(t.Context(), other, accepted.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "yours", changed.Description)
	assert.Equal(t, otherID, changed.TargetProjectID)
	assert.Equal(t, offer.Key, changed.Key)
	assert.Equal(t, "a.example.", changed.ZoneName)
	assert.Equal(t, []string{offer.ID}, open)
	assert.Equal(t, "COMPLETE", shown.Status)
	assert.Equal(t, zone.ID, shown.ZoneID)
	assert.Equal(t, offer.ID, shown.ZoneTransferRequestID)
	assert.Equal(t, otherID, shown.ProjectID)
	assert.False(t, shown.CreatedAt.IsZero())

	// Only an administrator lists accepts, which belong to the project that
	// received the zone. The options have no field for the header of all projects.
	_, err = transferaccept.List(other, transferaccept.ListOpts{Status: "COMPLETE"}).AllPages(t.Context())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	accepts := func() []string {
		return listedNames(t, transferaccept.List(admin, transferaccept.ListOpts{Status: "COMPLETE"}),
			transferaccept.ExtractTransferAccepts, func(a transferaccept.TransferAccept) string { return a.ID })
	}
	assert.Empty(t, accepts())
	admin.MoreHeaders = map[string]string{"X-Auth-All-Projects": "true"}
	assert.Equal(t, []string{accepted.ID}, accepts())
}

func TestGophercloudUpdatesDNSQuotas(t *testing.T) {
	client, admin, _, _ := dnsClients(t)
	project := createDNSZone(t, client, "a.example.").ProjectID
	limit := 1

	// The options have no field for the header that another project's quotas need.
	refusal := quotas.Update(t.Context(), admin, project, quotas.UpdateOpts{Zones: &limit}).Err
	admin.MoreHeaders = map[string]string{"X-Auth-All-Projects": "true"}
	changed, err := quotas.Update(t.Context(), admin, project, quotas.UpdateOpts{Zones: &limit}).Extract()
	require.NoError(t, err)
	_, createErr := zones.Create(t.Context(), client, zones.CreateOpts{
		Name: "b.example.", Email: "admin@example.com",
	}).Extract()

	assert.Equal(t, quotas.Quota{
		APIExporterSize: 1000, RecordsetRecords: 20, ZoneRecords: 500, ZoneRecordsets: 500, Zones: 1,
	}, *changed)
	assert.True(t, gophercloud.ResponseCodeIs(createErr, http.StatusRequestEntityTooLarge), "%v", createErr)
	assert.True(t, gophercloud.ResponseCodeIs(refusal, http.StatusForbidden), "%v", refusal)
}
