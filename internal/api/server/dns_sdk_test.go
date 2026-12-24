package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/recordsets"
	transferaccept "github.com/gophercloud/gophercloud/v2/openstack/dns/v2/transfer/accept"
	transferrequest "github.com/gophercloud/gophercloud/v2/openstack/dns/v2/transfer/request"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/zones"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dnsClient(t *testing.T, provider *gophercloud.ProviderClient) *gophercloud.ServiceClient {
	t.Helper()
	client, err := openstack.NewDNSV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	return client
}

func TestGophercloudManagesZonesAndRecordSets(t *testing.T) {
	instance := startDNSServer(t)
	client := dnsClient(t, authenticate(t, instance))

	created, err := zones.Create(t.Context(), client, zones.CreateOpts{
		Name: "example.com.", Email: "admin@example.com", TTL: 600, Description: "for tests",
	}).Extract()
	require.NoError(t, err)
	zone, err := zones.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	set, err := recordsets.Create(t.Context(), client, zone.ID, recordsets.CreateOpts{
		Name: "www.example.com.", Type: "A", Records: []string{"192.0.2.1"}, TTL: 60,
	}).Extract()
	require.NoError(t, err)
	inherited := 0
	updated, err := recordsets.Update(t.Context(), client, zone.ID, set.ID, recordsets.UpdateOpts{
		TTL: &inherited, Records: []string{"192.0.2.2"},
	}).Extract()
	require.NoError(t, err)
	page, err := recordsets.ListByZone(client, zone.ID, recordsets.ListOpts{SortKey: "name", Limit: 1}).
		AllPages(t.Context())
	require.NoError(t, err)
	sets, err := recordsets.ExtractRecordSets(page)
	require.NoError(t, err)

	assert.Equal(t, "PENDING", created.Status)
	assert.Equal(t, "ACTIVE", zone.Status)
	assert.Equal(t, 600, zone.TTL)
	assert.False(t, zone.CreatedAt.IsZero())
	assert.Equal(t, "PENDING", set.Status)
	assert.Equal(t, []string{"192.0.2.2"}, updated.Records)
	assert.Zero(t, updated.TTL)
	assert.Len(t, sets, 3)

	require.NoError(t, recordsets.Delete(t.Context(), client, zone.ID, set.ID).ExtractErr())
	_, err = zones.Delete(t.Context(), client, zone.ID).Extract()
	require.NoError(t, err)
	_, err = zones.Get(t.Context(), client, zone.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func TestGophercloudTransfersZones(t *testing.T) {
	instance := startDNSServer(t)
	createControlFixture(t, instance, secondFixtureBody)
	giver := dnsClient(t, authenticate(t, instance))
	taker := dnsClient(t, authenticateSecond(t, instance))
	zone, err := zones.Create(t.Context(), giver, zones.CreateOpts{
		Name: "example.com.", Email: "admin@example.com",
	}).Extract()
	require.NoError(t, err)

	offer, err := transferrequest.Create(t.Context(), giver, zone.ID, transferrequest.CreateOpts{Description: "yours"}).Extract()
	require.NoError(t, err)
	accepted, err := transferaccept.Create(t.Context(), taker, transferaccept.CreateOpts{
		Key: offer.Key, ZoneTransferRequestID: offer.ID,
	}).Extract()
	require.NoError(t, err)
	moved, err := zones.Get(t.Context(), taker, zone.ID).Extract()
	require.NoError(t, err)
	used, err := transferrequest.Get(t.Context(), giver, offer.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "COMPLETE", accepted.Status)
	assert.Equal(t, zone.ID, accepted.ZoneID)
	assert.Equal(t, accepted.ProjectID, moved.ProjectID)
	assert.Equal(t, "COMPLETE", used.Status)
}

func TestGophercloudReadsDNSQuotas(t *testing.T) {
	instance := startDNSServer(t)
	provider := authenticate(t, instance)
	client := dnsClient(t, provider)

	quota, err := quotas.Get(t.Context(), client, volumeProjectID(t, provider)).Extract()
	require.NoError(t, err)

	assert.Equal(t, 10, quota.Zones)
	assert.Equal(t, 20, quota.RecordsetRecords)
}
