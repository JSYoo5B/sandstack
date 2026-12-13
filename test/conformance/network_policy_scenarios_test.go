package conformance

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkPolicyRoles(t *testing.T, env *Env) {
	readerSession := env.Reader()
	reader := readerSession.Network()
	admin := env.Admin().Network()
	member := env.Primary().Network()
	ctx := env.Ctx()

	pages, err := networks.List(reader, networks.ListOpts{Name: env.Name("network")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	_, err = networks.Create(ctx, reader, networks.CreateOpts{Name: env.Name("network")}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	shared := true
	_, err = networks.Create(ctx, member, networks.CreateOpts{Name: env.Name("shared"), Shared: &shared}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	owned, err := networks.Create(ctx, admin, networks.CreateOpts{
		Name: env.Name("reader-network"), ProjectID: readerSession.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("network "+owned.ID, func(ctx context.Context) error {
		return networks.Delete(ctx, admin, owned.ID).ExtractErr()
	})

	assert.Equal(t, readerSession.ProjectID(), owned.ProjectID)

	read, err := networks.Get(ctx, reader, owned.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, owned.Name, read.Name)

	renamed := env.Name("renamed")
	_, err = networks.Update(ctx, reader, owned.ID, networks.UpdateOpts{Name: &renamed}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = subnets.Create(ctx, reader, subnets.CreateOpts{
		NetworkID: owned.ID, CIDR: "192.0.2.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	err = networks.Delete(ctx, reader, owned.ID).ExtractErr()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, networks.Delete(ctx, admin, owned.ID).ExtractErr())
	_, err = networks.Get(ctx, reader, owned.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func networkAdminLists(t *testing.T, env *Env) {
	primary := env.Primary()
	member := primary.Network()
	admin := env.Admin().Network()
	ctx := env.Ctx()
	network, subnet := createNetworkWithSubnet(t, env, member)
	port := createPort(t, env, member, network.ID, "port")

	networkPages, err := networks.List(admin, networks.ListOpts{
		ProjectID: primary.ProjectID(), Name: network.Name,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(networkPages)
	require.NoError(t, err)

	require.Len(t, listedNetworks, 1)
	assert.Equal(t, network.ID, listedNetworks[0].ID)

	subnetPages, err := subnets.List(admin, subnets.ListOpts{
		ProjectID: primary.ProjectID(), NetworkID: network.ID,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(subnetPages)
	require.NoError(t, err)

	require.Len(t, listedSubnets, 1)
	assert.Equal(t, subnet.ID, listedSubnets[0].ID)

	portPages, err := ports.List(admin, ports.ListOpts{
		ProjectID: primary.ProjectID(), NetworkID: network.ID, Name: port.Name,
	}).AllPages(ctx)
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)

	require.Len(t, listedPorts, 1)
	assert.Equal(t, port.ID, listedPorts[0].ID)

	otherPages, err := networks.List(admin, networks.ListOpts{
		ProjectID: env.Admin().ProjectID(), Name: network.Name,
	}).AllPages(ctx)
	require.NoError(t, err)
	other, err := networks.ExtractNetworks(otherPages)
	require.NoError(t, err)

	assert.Empty(t, other)
}

func networkAdminQuotas(t *testing.T, env *Env) {
	project := env.AdminProject("quota")
	admin := env.Admin().Network()
	member := env.Primary().Network()
	ctx := env.Ctx()
	limit := 7

	updated, err := quotas.Update(ctx, admin, project.ID, quotas.UpdateOpts{Network: &limit}).Extract()
	require.NoError(t, err)
	env.Cleanup("network quotas of "+project.ID, func(ctx context.Context) error {
		return quotas.Delete(ctx, admin, project.ID).ExtractErr()
	})

	assert.Equal(t, limit, updated.Network)

	read, err := quotas.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, limit, read.Network)

	_, err = quotas.Get(ctx, member, project.ID).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = quotas.Update(ctx, member, project.ID, quotas.UpdateOpts{Network: &limit}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	err = quotas.Delete(ctx, member, project.ID).ExtractErr()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, quotas.Delete(ctx, admin, project.ID).ExtractErr())
	err = quotas.Delete(ctx, admin, project.ID).ExtractErr()

	assertStatusCode(t, err, http.StatusNotFound)

	reset, err := quotas.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.NotEqual(t, limit, reset.Network)
}

func networkAdminFloatingIPs(t *testing.T, env *Env) {
	primary := env.Primary()
	member := primary.Network()
	admin := env.Admin().Network()
	ctx := env.Ctx()
	var externalID, address string
	var pool *subnets.Subnet
	env.Quietly(func() {
		externalID = externalNetwork(t, env, member)
		pool, address = freeExternalAddress(t, env, admin, externalID)
	})
	env.Alias(externalID, "external-network")
	env.Alias(pool.ID, fmt.Sprintf("external-subnet-v%d", pool.IPVersion))
	env.normalizer.Scrub(address, "floating-address")

	created, err := floatingips.Create(ctx, admin, floatingips.CreateOpts{
		FloatingNetworkID: externalID,
		FloatingIP:        address,
		ProjectID:         primary.ProjectID(),
		Description:       "conformance floating IP",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("floating IP "+created.ID, func(ctx context.Context) error {
		return floatingips.Delete(ctx, admin, created.ID).ExtractErr()
	})

	assert.Equal(t, address, created.FloatingIP)
	assert.Equal(t, primary.ProjectID(), created.ProjectID)

	owned, err := floatingips.Get(ctx, member, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, address, owned.FloatingIP)

	_, err = floatingips.Create(ctx, member, floatingips.CreateOpts{
		FloatingNetworkID: externalID, FloatingIP: address,
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = floatingips.Create(ctx, admin, floatingips.CreateOpts{
		FloatingNetworkID: externalID, FloatingIP: address, ProjectID: primary.ProjectID(),
	}).Extract()

	assertStatusCode(t, err, http.StatusConflict)

	require.NoError(t, floatingips.Delete(ctx, admin, created.ID).ExtractErr())
	_, err = floatingips.Get(ctx, member, created.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func freeExternalAddress(
	t *testing.T, env *Env, admin *gophercloud.ServiceClient, networkID string,
) (*subnets.Subnet, string) {
	t.Helper()
	ctx := env.Ctx()
	subnetPages, err := subnets.List(admin, subnets.ListOpts{NetworkID: networkID, IPVersion: 4}).AllPages(ctx)
	require.NoError(t, err)
	candidates, err := subnets.ExtractSubnets(subnetPages)
	require.NoError(t, err)
	require.NotEmpty(t, candidates, "the external network has an IPv4 subnet")

	used := map[netip.Addr]bool{}
	portPages, err := ports.List(admin, ports.ListOpts{NetworkID: networkID}).AllPages(ctx)
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)
	for _, port := range listedPorts {
		for _, fixed := range port.FixedIPs {
			if parsed, err := netip.ParseAddr(fixed.IPAddress); err == nil {
				used[parsed] = true
			}
		}
	}
	floatingPages, err := floatingips.List(admin, floatingips.ListOpts{FloatingNetworkID: networkID}).AllPages(ctx)
	require.NoError(t, err)
	floating, err := floatingips.ExtractFloatingIPs(floatingPages)
	require.NoError(t, err)
	for _, ip := range floating {
		if parsed, err := netip.ParseAddr(ip.FloatingIP); err == nil {
			used[parsed] = true
		}
	}

	for index := range candidates {
		subnet := &candidates[index]
		for _, allocation := range subnet.AllocationPools {
			start, startErr := netip.ParseAddr(allocation.Start)
			end, endErr := netip.ParseAddr(allocation.End)
			if startErr != nil || endErr != nil {
				continue
			}
			for address := end; address.IsValid() && address.Compare(start) >= 0; address = address.Prev() {
				if !used[address] {
					return subnet, address.String()
				}
			}
		}
	}
	require.FailNow(t, "the external IPv4 subnets have no free address")
	return nil, ""
}
