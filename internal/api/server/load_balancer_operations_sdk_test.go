package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/amphorae"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/flavorprofiles"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/listeners"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/monitors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/pools"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/quotas"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// listedNames follows every page of a list and names its records in order.
func listedNames[T any](
	t *testing.T, pager pagination.Pager, extract func(pagination.Page) ([]T, error), name func(T) string,
) []string {
	t.Helper()
	pages, err := pager.AllPages(t.Context())
	require.NoError(t, err)
	records, err := extract(pages)
	require.NoError(t, err)
	names := make([]string, len(records))
	for i, record := range records {
		names[i] = name(record)
	}
	return names
}

func requireNotFound(t *testing.T, err error) {
	t.Helper()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// loadBalancerClients returns a client of a member and one of an administrator.
func loadBalancerClients(t *testing.T) (member, admin *gophercloud.ServiceClient, subnetID string) {
	t.Helper()
	instance := startLoadBalancerServer(t)
	member, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	elevated := *member
	elevated.ProviderClient = &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID}
	return member, &elevated, newLoadBalancerCaller(t, instance).subnet(t)
}

func TestGophercloudUpdatesAndListsLoadBalancers(t *testing.T) {
	client, admin, subnetID := loadBalancerClients(t)
	blue, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		Name: "blue", VipSubnetID: subnetID, Tags: []string{"old"},
	}).Extract()
	require.NoError(t, err)
	green, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		Name: "green", VipSubnetID: subnetID, Tags: []string{"kept"},
	}).Extract()
	require.NoError(t, err)
	name, description, down, tags := "azure", "renamed", false, []string{"new", "kept"}

	_, err = loadbalancers.Update(t.Context(), client, blue.ID, loadbalancers.UpdateOpts{
		Name: &name, Description: &description, AdminStateUp: &down, Tags: &tags,
	}).Extract()
	require.NoError(t, err)
	updated, err := loadbalancers.Get(t.Context(), client, blue.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, updated.Name)
	assert.Equal(t, description, updated.Description)
	assert.False(t, updated.AdminStateUp)
	assert.ElementsMatch(t, tags, updated.Tags)
	assert.Equal(t, "ACTIVE", updated.ProvisioningStatus)
	assert.Equal(t, blue.VipAddress, updated.VipAddress)
	assert.False(t, updated.UpdatedAt.IsZero())
	for filter, test := range map[string]struct {
		opts loadbalancers.ListOpts
		want []string
	}{
		"pages":       {loadbalancers.ListOpts{Limit: 1, SortKey: "name", SortDir: "desc"}, []string{"green", "azure"}},
		"name":        {loadbalancers.ListOpts{Name: "green"}, []string{"green"}},
		"admin state": {loadbalancers.ListOpts{AdminStateUp: &down}, []string{"azure"}},
		"VIP port":    {loadbalancers.ListOpts{VipPortID: green.VipPortID}, []string{"green"}},
		"tags":        {loadbalancers.ListOpts{Tags: []string{"new", "kept"}}, []string{"azure"}},
		"any tag":     {loadbalancers.ListOpts{TagsAny: []string{"new", "old"}}, []string{"azure"}},
		"not tags":    {loadbalancers.ListOpts{TagsNot: []string{"new", "kept"}}, []string{"green"}},
		"no tag":      {loadbalancers.ListOpts{TagsNotAny: []string{"kept"}}, []string{}},
	} {
		assert.Equal(t, test.want, listedNames(t, loadbalancers.List(client, test.opts),
			loadbalancers.ExtractLoadBalancers, func(b loadbalancers.LoadBalancer) string { return b.Name }), filter)
	}

	err = loadbalancers.Failover(t.Context(), client, green.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	require.NoError(t, loadbalancers.Failover(t.Context(), admin, green.ID).ExtractErr())
	replaced, err := loadbalancers.Get(t.Context(), client, green.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", replaced.ProvisioningStatus)
	assert.Equal(t, green.VipAddress, replaced.VipAddress)
}

func TestGophercloudUpdatesListenersPoolsAndMonitors(t *testing.T) {
	client, _, subnetID := loadBalancerClients(t)
	balancer, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		Name: "web", VipSubnetID: subnetID,
	}).Extract()
	require.NoError(t, err)

	t.Run("listener", func(t *testing.T) {
		created, err := listeners.Create(t.Context(), client, listeners.CreateOpts{
			Name: "http", LoadbalancerID: balancer.ID, Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
		}).Extract()
		require.NoError(t, err)
		name, connections, timeout := "front", 100, 1000
		headers, ranges := map[string]string{"X-Forwarded-Port": "true"}, []string{"192.0.2.0/24"}

		_, err = listeners.Update(t.Context(), client, created.ID, listeners.UpdateOpts{
			Name: &name, ConnLimit: &connections, TimeoutClientData: &timeout,
			InsertHeaders: &headers, AllowedCIDRs: &ranges,
		}).Extract()
		require.NoError(t, err)
		updated, err := listeners.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)

		assert.Equal(t, name, updated.Name)
		assert.Equal(t, connections, updated.ConnLimit)
		assert.Equal(t, timeout, updated.TimeoutClientData)
		assert.Equal(t, headers, updated.InsertHeaders)
		assert.Equal(t, ranges, updated.AllowedCIDRs)
		assert.Equal(t, 80, updated.ProtocolPort)
		assert.Equal(t, []listeners.LoadBalancerID{{ID: balancer.ID}}, updated.Loadbalancers)
		require.NoError(t, listeners.Delete(t.Context(), client, created.ID).ExtractErr())
		requireNotFound(t, listeners.Get(t.Context(), client, created.ID).Err)
	})

	pool, err := pools.Create(t.Context(), client, pools.CreateOpts{
		Name: "backends", LoadbalancerID: balancer.ID, Protocol: pools.ProtocolHTTP, LBMethod: pools.LBMethodRoundRobin,
	}).Extract()
	require.NoError(t, err)
	_, err = pools.Create(t.Context(), client, pools.CreateOpts{
		Name: "spare", LoadbalancerID: balancer.ID, Protocol: pools.ProtocolTCP, LBMethod: pools.LBMethodRoundRobin,
	}).Extract()
	require.NoError(t, err)

	t.Run("pool", func(t *testing.T) {
		name, persistence := "servers", pools.SessionPersistence{Type: "APP_COOKIE", CookieName: "session"}

		_, err := pools.Update(t.Context(), client, pool.ID, pools.UpdateOpts{
			Name: &name, LBMethod: pools.LBMethodSourceIp, Persistence: &persistence,
		}).Extract()
		require.NoError(t, err)
		updated, err := pools.Get(t.Context(), client, pool.ID).Extract()
		require.NoError(t, err)

		assert.Equal(t, name, updated.Name)
		assert.Equal(t, "SOURCE_IP", updated.LBMethod)
		assert.Equal(t, persistence, updated.Persistence)
		assert.Equal(t, []pools.LoadBalancerID{{ID: balancer.ID}}, updated.Loadbalancers)
		for filter, test := range map[string]struct {
			opts pools.ListOpts
			want []string
		}{
			"pages": {pools.ListOpts{
				LoadbalancerID: balancer.ID, Limit: 1, SortKey: "name", SortDir: "asc",
			}, []string{"servers", "spare"}},
			"protocol":  {pools.ListOpts{Protocol: "TCP"}, []string{"spare"}},
			"algorithm": {pools.ListOpts{LBMethod: "SOURCE_IP"}, []string{"servers"}},
		} {
			assert.Equal(t, test.want, listedNames(t, pools.List(client, test.opts),
				pools.ExtractPools, func(p pools.Pool) string { return p.Name }), filter)
		}
	})

	t.Run("members", func(t *testing.T) {
		ids := map[string]string{}
		for name, address := range map[string]string{"one": "192.0.2.51", "two": "192.0.2.52"} {
			member, err := pools.CreateMember(t.Context(), client, pool.ID, pools.CreateMemberOpts{
				Name: name, Address: address, ProtocolPort: 8080,
			}).Extract()
			require.NoError(t, err)
			ids[name] = member.ID
		}
		names := func(opts pools.ListMembersOpts) []string {
			return listedNames(t, pools.ListMembers(client, pool.ID, opts),
				pools.ExtractMembers, func(m pools.Member) string { return m.Name })
		}

		assert.Equal(t, []string{"one", "two"}, names(pools.ListMembersOpts{Limit: 1, SortKey: "name", SortDir: "asc"}))
		assert.Equal(t, []string{"two"}, names(pools.ListMembersOpts{Address: "192.0.2.52", ProtocolPort: 8080}))
		require.NoError(t, pools.DeleteMember(t.Context(), client, pool.ID, ids["one"]).ExtractErr())
		assert.Equal(t, []string{"two"}, names(pools.ListMembersOpts{}))
	})

	t.Run("monitor", func(t *testing.T) {
		created, err := monitors.Create(t.Context(), client, monitors.CreateOpts{
			Name: "check", PoolID: pool.ID, Type: monitors.TypeHTTP, Delay: 5, Timeout: 3, MaxRetries: 3,
		}).Extract()
		require.NoError(t, err)
		name, version, domain := "probe", "1.1", "example.test"

		_, err = monitors.Update(t.Context(), client, created.ID, monitors.UpdateOpts{
			Name: &name, Delay: 10, Timeout: 4, MaxRetries: 2, MaxRetriesDown: 5, URLPath: "/health",
			HTTPMethod: "HEAD", HTTPVersion: &version, DomainName: &domain, ExpectedCodes: "200-204",
		}).Extract()
		require.NoError(t, err)
		updated, err := monitors.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)

		assert.Equal(t, monitors.Monitor{
			ID: created.ID, Name: name, ProjectID: created.ProjectID, Type: "HTTP", Delay: 10, Timeout: 4,
			MaxRetries: 2, MaxRetriesDown: 5, HTTPMethod: "HEAD", HTTPVersion: version, URLPath: "/health",
			ExpectedCodes: "200-204", DomainName: domain, AdminStateUp: true, Pools: []monitors.PoolID{{ID: pool.ID}},
			ProvisioningStatus: "ACTIVE", OperatingStatus: updated.OperatingStatus, Tags: []string{},
		}, *updated)
		for filter, test := range map[string]struct {
			opts monitors.ListOpts
			want []string
		}{
			"pool":  {monitors.ListOpts{PoolID: pool.ID}, []string{name}},
			"delay": {monitors.ListOpts{Delay: 5}, []string{}},
			"type":  {monitors.ListOpts{Type: "HTTP", HTTPMethod: "HEAD"}, []string{name}},
		} {
			assert.Equal(t, test.want, listedNames(t, monitors.List(client, test.opts),
				monitors.ExtractMonitors, func(m monitors.Monitor) string { return m.Name }), filter)
		}
		require.NoError(t, monitors.Delete(t.Context(), client, created.ID).ExtractErr())
		requireNotFound(t, monitors.Get(t.Context(), client, created.ID).Err)
	})
}

func TestGophercloudAdministersTheLoadBalancerService(t *testing.T) {
	client, admin, _ := loadBalancerClients(t)

	t.Run("versions", func(t *testing.T) {
		pages, err := apiversions.List(client).AllPages(t.Context())
		require.NoError(t, err)
		versions, err := apiversions.ExtractAPIVersions(pages)
		require.NoError(t, err)
		require.NotEmpty(t, versions)

		assert.Equal(t, apiversions.APIVersion{ID: "v2.0", Status: "SUPPORTED"}, versions[0])
		assert.Equal(t, "CURRENT", versions[len(versions)-1].Status)
	})

	t.Run("quota", func(t *testing.T) {
		const project = "11111111-2222-3333-4444-555555555555"
		limit := 3

		changed, err := quotas.Update(t.Context(), admin, project, quotas.UpdateOpts{
			Pool: &limit, Healthmonitor: &limit,
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, quotas.Delete(t.Context(), admin, project).ExtractErr())
		restored, err := quotas.Get(t.Context(), admin, project).Extract()
		require.NoError(t, err)

		assert.Equal(t, limit, changed.Pool)
		assert.Equal(t, limit, changed.Healthmonitor)
		assert.Equal(t, quotas.Quota{
			Loadbalancer: -1, Listener: -1, Member: -1, Pool: -1, Healthmonitor: -1, L7Policy: -1, L7Rule: -1,
		}, *restored)
	})

	t.Run("flavor", func(t *testing.T) {
		profile, err := flavorprofiles.Create(t.Context(), admin, flavorprofiles.CreateOpts{
			Name: "single", ProviderName: "amphora", FlavorData: `{"loadbalancer_topology": "SINGLE"}`,
		}).Extract()
		require.NoError(t, err)
		changed, err := flavorprofiles.Update(t.Context(), admin, profile.ID, flavorprofiles.UpdateOpts{
			Name: "standby", FlavorData: `{"loadbalancer_topology": "ACTIVE_STANDBY"}`,
		}).Extract()
		require.NoError(t, err)
		created, err := flavors.Create(t.Context(), admin, flavors.CreateOpts{
			Name: "safe", Description: "Two amphorae", FlavorProfileId: profile.ID, Enabled: true,
		}).Extract()
		require.NoError(t, err)
		shown, err := flavors.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)

		assert.Equal(t, flavorprofiles.FlavorProfile{
			ID: profile.ID, Name: "standby", ProviderName: "amphora",
			FlavorData: `{"loadbalancer_topology": "ACTIVE_STANDBY"}`,
		}, *changed)
		assert.Equal(t, flavors.Flavor{
			ID: created.ID, Name: "safe", Description: "Two amphorae", Enabled: true, FlavorProfileId: profile.ID,
		}, *shown)
	})

	// Load balancers have no amphorae here, so their administration is not served.
	t.Run("amphorae", func(t *testing.T) {
		const id = "11111111-2222-3333-4444-555555555555"
		_, err := amphorae.List(admin, amphorae.ListOpts{Role: "MASTER"}).AllPages(t.Context())

		requireNotFound(t, err)
		requireNotFound(t, amphorae.Get(t.Context(), admin, id).Err)
		requireNotFound(t, amphorae.Failover(t.Context(), admin, id).Err)
	})
}
