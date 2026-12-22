package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/usage"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const usagePath = "/os-simple-tenant-usage"

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py#L256-L357
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/usage/requests.go
func TestGophercloudReadsUsageOfDeletedServers(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.40")
	ctx := t.Context()
	server, err := servers.Get(ctx, client, fixtureServerID).Extract()
	require.NoError(t, err)
	require.NoError(t, servers.Delete(ctx, client, fixtureServerID).ExtractErr())
	start, end := time.Now().Add(-time.Hour).UTC(), time.Now().Add(time.Hour).UTC()

	allPages, err := usage.AllTenants(client, usage.AllTenantsOpts{
		Detailed: true, Start: &start, End: &end, Limit: 1,
	}).AllPages(ctx)
	require.NoError(t, err)
	all, err := usage.ExtractAllTenants(allPages)
	require.NoError(t, err)
	var single *usage.TenantUsage
	err = usage.SingleTenant(client, server.TenantID, usage.SingleTenantOpts{Start: &start, End: &end}).EachPage(
		ctx, func(_ context.Context, page pagination.Page) (bool, error) {
			var extractErr error
			single, extractErr = usage.ExtractSingleTenant(page)
			return true, extractErr
		})
	require.NoError(t, err)

	require.Len(t, all, 1)
	require.Len(t, all[0].ServerUsages, 1)
	deleted := all[0].ServerUsages[0]
	assert.Equal(t, server.TenantID, all[0].TenantID)
	assert.Equal(t, fixtureServerID, deleted.InstanceID)
	assert.Equal(t, "terminated", deleted.State)
	assert.False(t, deleted.StartedAt.IsZero())
	assert.False(t, deleted.EndedAt.IsZero())
	assert.Positive(t, deleted.VCPUs)
	assert.InDelta(t, deleted.Hours*float64(deleted.VCPUs), all[0].TotalVCPUsUsage, 1e-9)
	require.NotNil(t, single)
	assert.Equal(t, all[0].ServerUsages, single.ServerUsages)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/simple_tenant_usage.py#L21-L64
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/simple_tenant_usage.py#L24-L46
func TestNovaUsageWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	call := func(token, version, path string) (int, string) {
		t.Helper()
		status, _, data := computeVersionCall(t, instance, token, version, http.MethodGet, usagePath+path, "")
		return status, string(data)
	}
	fault := func(status int, kind, message string) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{kind: map[string]any{"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}
	window := "start=2000-01-01T00:00:00&end=2100-01-01T00:00:00"

	status, body := call(admin, "2.39", "?limit=bad&marker=missing&"+window)
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, "server_usages")
	assert.NotContains(t, body, "links")

	status, body = call(admin, "2.40", "?limit=1&detailed=1&extra=1&"+window)
	require.Equal(t, http.StatusOK, status, body)
	var first struct {
		Usages []struct {
			TenantID string `json:"tenant_id"`
		} `json:"tenant_usages"`
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"tenant_usages_links"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &first))
	require.Len(t, first.Usages, 1)
	require.Len(t, first.Links, 1)
	assert.Equal(t, "next", first.Links[0].Rel)
	assert.Contains(t, first.Links[0].Href, usagePath+
		"?detailed=1&end=2100-01-01T00%3A00%3A00&limit=1&marker="+fixtureServerID+"&start=2000-01-01T00%3A00%3A00")
	tenant := first.Usages[0].TenantID

	status, body = call(member, "2.40", "/"+tenant+"?marker="+fixtureServerID+"&"+window)
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"tenant_usage":{}}`, body)

	status, body = call(admin, "", "?end=2000-01-01T00:00:00&start=1999-01-01T00:00:00")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"tenant_usages":[]}`, body)

	status, body = call(member, "", "")
	assert.Equal(t, http.StatusForbidden, status, body)
	status, body = call(member, "", "/other")
	assert.Equal(t, http.StatusForbidden, status, body)

	for _, test := range []struct{ version, query, message string }{
		{"2.1", "?start=yesterday", "Invalid datetime string: Datetime is in invalid format"},
		{"2.1", "?end=2000-01-01T00:00:00",
			"Invalid start time. The start time cannot occur after the end time."},
		{"2.40", "?marker=missing", "Marker missing could not be found."},
		{"2.40", "?limit=-1", "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"2.75", "?extra=1", "Additional properties are not allowed ('extra' was unexpected)"},
		{"2.75", "/other?detailed=1", "Additional properties are not allowed ('detailed' was unexpected)"},
	} {
		status, body = call(admin, test.version, test.query)

		require.Equal(t, http.StatusBadRequest, status, body)
		assert.JSONEq(t, fault(status, "badRequest", test.message), body, test.query)
	}
}
