package conformance

import (
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/hypervisors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/services"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Hours and uptime depend on when a server ran, so the report that lists the
// scenario's server is not recorded.
func computeUsage(t *testing.T, env *Env) {
	project := env.AdminProject("usage")
	admin := env.Admin().Compute()
	fixture := prepareCompute(t, env)
	member := fixture.client
	ctx := env.Ctx()
	start := time.Now().UTC().Add(-24 * time.Hour)
	id := bootServer(t, env, fixture, env.Name("server"), nil)

	var report struct {
		TenantUsage usage.TenantUsage `json:"tenant_usage"`
	}
	env.Quietly(func() {
		query, err := usage.SingleTenantOpts{Start: &start}.ToUsageSingleTenantQuery()
		require.NoError(t, err)
		_, err = member.Get(ctx,
			member.ServiceURL("os-simple-tenant-usage", env.Primary().ProjectID())+query, &report, nil)
		require.NoError(t, err)
	})
	servers := make([]string, 0, len(report.TenantUsage.ServerUsages))
	for _, server := range report.TenantUsage.ServerUsages {
		servers = append(servers, server.InstanceID)
	}

	assert.Contains(t, servers, id)

	var unused struct {
		TenantUsage map[string]any `json:"tenant_usage"`
	}
	_, err := admin.Get(ctx, admin.ServiceURL("os-simple-tenant-usage", project.ID), &unused, nil)
	require.NoError(t, err)

	assert.Empty(t, unused.TenantUsage)

	_, err = member.Get(ctx, member.ServiceURL("os-simple-tenant-usage", project.ID), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = member.Get(ctx, member.ServiceURL("os-simple-tenant-usage"), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = admin.Get(ctx, admin.ServiceURL("os-simple-tenant-usage", project.ID)+"?start=yesterday", nil, nil)

	assertStatusCode(t, err, http.StatusBadRequest)
}

// The hosts of a cloud are its own configuration, so their reads are not recorded.
func computeAdminHosts(t *testing.T, env *Env) {
	admin := env.Admin().Compute()
	member := env.Primary().Compute()
	ctx := env.Ctx()
	var nodes []hypervisors.Hypervisor
	var records []services.Service
	env.Quietly(func() {
		pages, err := hypervisors.List(admin, nil).AllPages(ctx)
		require.NoError(t, err)
		nodes, err = hypervisors.ExtractHypervisors(pages)
		require.NoError(t, err)
		pages, err = services.List(admin, services.ListOpts{Binary: "nova-compute"}).AllPages(ctx)
		require.NoError(t, err)
		records, err = services.ExtractServices(pages)
		require.NoError(t, err)
	})
	hosts := map[string]bool{}
	for _, record := range records {
		assert.Equal(t, "nova-compute", record.Binary)
		hosts[record.Host] = true
	}

	require.NotEmpty(t, nodes)
	for _, node := range nodes {
		assert.NotEmpty(t, node.HypervisorHostname)
		assert.True(t, hosts[node.Service.Host], node.Service.Host)
	}

	_, err := member.Get(ctx, member.ServiceURL("os-hypervisors", "detail"), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = member.Get(ctx, member.ServiceURL("os-services"), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	admin.Microversion = "2.53"

	assertStatusCode(t, hypervisors.Get(ctx, admin, missingComputeID).Err, http.StatusNotFound)
}
