package conformance

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/recordsets"
	"github.com/gophercloud/gophercloud/v2/openstack/dns/v2/zones"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dnsLifecycle(t *testing.T, env *Env) {
	env.RequireService("dns", openstack.NewDNSV2)
	client := env.Primary().DNS()
	ctx := env.Ctx()
	name := env.Name("zone") + ".example.com."

	zone, err := zones.Create(ctx, client, zones.CreateOpts{
		Name: name, Email: "admin@example.com", TTL: 600, Description: "conformance",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("zone "+zone.ID, func(ctx context.Context) error {
		_, err := zones.Delete(ctx, client, zone.ID).Extract()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return zones.Get(ctx, client, zone.ID).Err
		})
	})
	waitForZone(env, client, zone.ID)

	set, err := recordsets.Create(ctx, client, zone.ID, recordsets.CreateOpts{
		Name: "www." + name, Type: "A", Records: []string{"192.0.2.1"}, TTL: 60,
	}).Extract()
	require.NoError(t, err)
	waitForRecordSet(env, client, zone.ID, set.ID)
	ttl := 120
	updated, err := recordsets.Update(ctx, client, zone.ID, set.ID, recordsets.UpdateOpts{
		TTL: &ttl, Records: []string{"192.0.2.2"},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{"192.0.2.2"}, updated.Records)
	waitForRecordSet(env, client, zone.ID, set.ID)

	pages, err := zones.List(client, zones.ListOpts{Name: name}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := zones.ExtractZones(pages)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
	pages, err = recordsets.ListByZone(client, zone.ID, recordsets.ListOpts{Type: "A"}).AllPages(ctx)
	require.NoError(t, err)
	sets, err := recordsets.ExtractRecordSets(pages)
	require.NoError(t, err)
	assert.Len(t, sets, 1)

	_, duplicateErr := zones.Create(ctx, client, zones.CreateOpts{Name: name, Email: "admin@example.com"}).Extract()
	assertStatusCode(t, duplicateErr, http.StatusConflict)
	_, relativeErr := zones.Create(ctx, client, zones.CreateOpts{
		Name: env.Name("relative") + ".example.com", Email: "admin@example.com",
	}).Extract()
	assertStatusCode(t, relativeErr, http.StatusBadRequest)
	_, addressErr := recordsets.Create(ctx, client, zone.ID, recordsets.CreateOpts{
		Name: "bad." + name, Type: "A", Records: []string{"not-an-address"},
	}).Extract()
	assertStatusCode(t, addressErr, http.StatusBadRequest)
	_, existingErr := recordsets.Create(ctx, client, zone.ID, recordsets.CreateOpts{
		Name: "www." + name, Type: "A", Records: []string{"192.0.2.3"},
	}).Extract()
	assertStatusCode(t, existingErr, http.StatusConflict)
	assertStatusCode(t, zones.Get(ctx, env.Alt().DNS(), zone.ID).Err, http.StatusNotFound)

	require.NoError(t, recordsets.Delete(ctx, client, zone.ID, set.ID).ExtractErr())
	env.PollUntilGone("deleted record set", func(ctx context.Context) error {
		return recordsets.Get(ctx, client, zone.ID, set.ID).Err
	})
}

func waitForZone(env *Env, client *gophercloud.ServiceClient, id string) {
	env.t.Helper()
	env.Poll("active zone", func(ctx context.Context) error {
		return waitForDNSStatus(ctx, func(ctx context.Context) (string, error) {
			zone, err := zones.Get(ctx, client, id).Extract()
			if err != nil {
				return "", err
			}
			return zone.Status, nil
		})
	})
}

func waitForRecordSet(env *Env, client *gophercloud.ServiceClient, zoneID, id string) {
	env.t.Helper()
	env.Poll("active record set", func(ctx context.Context) error {
		return waitForDNSStatus(ctx, func(ctx context.Context) (string, error) {
			set, err := recordsets.Get(ctx, client, zoneID, id).Extract()
			if err != nil {
				return "", err
			}
			return set.Status, nil
		})
	})
}

func waitForDNSStatus(ctx context.Context, read func(context.Context) (string, error)) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		status, err := read(ctx)
		if err != nil {
			return false, err
		}
		if status == "ERROR" {
			return false, fmt.Errorf("DNS resource is in ERROR")
		}
		return status == "ACTIVE", nil
	})
}
