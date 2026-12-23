package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/hypervisors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/services"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/osinherit"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/trusts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_inherit.py
func TestGophercloudManagesInheritedRoles(t *testing.T) {
	instance := startServer(t, "")
	admin := adminIdentityClient(t, instance)
	userID := createWireUser(t, instance, admin.Token(), "inheritor")
	role, err := roles.Create(t.Context(), admin, roles.CreateOpts{Name: "inherited-observer"}).Extract()
	require.NoError(t, err)
	onDomain := osinherit.ValidateOpts{UserID: userID, DomainID: "default"}

	absent := osinherit.Validate(t.Context(), admin, role.ID, onDomain).ExtractErr()
	assigned := osinherit.Assign(t.Context(), admin, role.ID,
		osinherit.AssignOpts{UserID: userID, DomainID: "default"}).ExtractErr()
	present := osinherit.Validate(t.Context(), admin, role.ID, onDomain).ExtractErr()
	removed := osinherit.Unassign(t.Context(), admin, role.ID,
		osinherit.UnassignOpts{UserID: userID, DomainID: "default"}).ExtractErr()
	gone := osinherit.Validate(t.Context(), admin, role.ID, onDomain).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(absent, http.StatusNotFound), "%v", absent)
	require.NoError(t, assigned)
	assert.NoError(t, present)
	require.NoError(t, removed)
	assert.True(t, gophercloud.ResponseCodeIs(gone, http.StatusNotFound), "%v", gone)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/trusts.py
func TestGophercloudChecksTrustRole(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := identityClient(t, provider, instance.URL)
	trustee := createWireUser(t, instance, issueAdminToken(t, instance, "").ID, "role-checked-trustee")
	trust, err := trusts.Create(t.Context(), client, trusts.CreateOpts{
		TrustorUserID: tokenUserID(t, provider), TrusteeUserID: trustee, ProjectID: tokenProjectID(t, provider),
		Roles: []trusts.Role{{Name: "member"}},
	}).Extract()
	require.NoError(t, err)

	delegated := trusts.CheckRole(t.Context(), client, trust.ID, trust.Roles[0].ID).ExtractErr()
	other := trusts.CheckRole(t.Context(), client, trust.ID, "unknown").ExtractErr()

	assert.NoError(t, delegated)
	assert.True(t, gophercloud.ResponseCodeIs(other, http.StatusNotFound), "%v", other)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/evacuate.py
func TestGophercloudForcesDownAServiceAndEvacuates(t *testing.T) {
	instance := startServer(t, "")
	admin := adminComputeClient(t, instance, "2.53")
	pages, err := services.List(admin, services.ListOpts{Binary: "nova-compute"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := services.ExtractServices(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	busy := servers.Evacuate(t.Context(), admin, fixtureServerID, servers.EvacuateOpts{}).Err
	updated, updateErr := services.Update(t.Context(), admin, listed[0].ID,
		services.UpdateOpts{ForcedDown: true}).Extract()
	password, evacuateErr := servers.Evacuate(t.Context(), adminComputeClient(t, instance, "2.1"), fixtureServerID,
		servers.EvacuateOpts{OnSharedStorage: true}).ExtractAdminPass()

	assert.True(t, gophercloud.ResponseCodeIs(busy, http.StatusBadRequest), "%v", busy)
	require.NoError(t, updateErr)
	assert.True(t, updated.ForcedDown)
	require.NoError(t, evacuateErr)
	assert.Empty(t, password)
	failed, err := servers.Get(t.Context(), admin, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ERROR", failed.Status)
	assert.Equal(t, "No valid host was found. ", failed.Fault.Message)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py
func TestGophercloudShowsHypervisorsAndDeletesServices(t *testing.T) {
	instance := startServer(t, "")
	admin := adminComputeClient(t, instance, "2.53")
	pages, err := hypervisors.List(admin, nil).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := hypervisors.ExtractHypervisors(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	pages, err = services.List(admin, services.ListOpts{Binary: "nova-scheduler"}).AllPages(t.Context())
	require.NoError(t, err)
	schedulers, err := services.ExtractServices(pages)
	require.NoError(t, err)
	require.Len(t, schedulers, 1)

	withServers := true
	shown, showErr := hypervisors.GetExt(t.Context(), admin, listed[0].ID,
		hypervisors.GetOpts{WithServers: &withServers}).Extract()
	deleteErr := services.Delete(t.Context(), admin, schedulers[0].ID).ExtractErr()
	repeated := services.Delete(t.Context(), admin, schedulers[0].ID).ExtractErr()

	require.NoError(t, showErr)
	assert.Equal(t, "sandstack", shown.HypervisorHostname)
	require.NotNil(t, shown.Servers)
	require.Len(t, *shown.Servers, 1)
	assert.Equal(t, fixtureServerID, (*shown.Servers)[0].UUID)
	require.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(repeated, http.StatusNotFound), "%v", repeated)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/security_groups.py
func TestGophercloudListsAndUpdatesProxiedSecurityGroups(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewComputeV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	group, err := secgroups.Create(t.Context(), client,
		secgroups.CreateOpts{Name: "web", Description: "before"}).Extract()
	require.NoError(t, err)

	description := "after"
	updated, updateErr := secgroups.Update(t.Context(), client, group.ID,
		secgroups.UpdateOpts{Name: "frontend", Description: &description}).Extract()
	pages, err := secgroups.List(client).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := secgroups.ExtractSecurityGroups(pages)
	require.NoError(t, err)

	require.NoError(t, updateErr)
	assert.Equal(t, "frontend", updated.Name)
	assert.Equal(t, "after", updated.Description)
	names := map[string]string{}
	for _, item := range listed {
		names[item.ID] = item.Name
	}
	assert.Equal(t, "frontend", names[group.ID])
}
