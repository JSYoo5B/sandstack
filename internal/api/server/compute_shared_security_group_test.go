package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L874-L903
// https://github.com/openstack/python-neutronclient/blob/11.6.0/neutronclient/v2_0/client.py#L418-L492
func TestGophercloudUsesSharedSecurityGroupByID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	adminNetwork := adminNetworkClient(t, instance.URL, admin)
	target := tokenProjectID(t, authenticate(t, instance))
	other := createGrantProject(t, instance, admin, "group-owner", "default")
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	partner, err := groups.Create(ctx, adminNetwork, groups.CreateOpts{Name: "partner", ProjectID: other}).Extract()
	require.NoError(t, err)

	hidden := secgroups.AddServer(ctx, clients.compute, serverID, partner.ID).ExtractErr()
	_, err = rbacpolicies.Create(ctx, adminNetwork, rbacpolicies.CreateOpts{
		ObjectType: "security_group", ObjectID: partner.ID,
		Action: rbacpolicies.ActionAccessShared, TargetTenant: target,
	}).Extract()
	require.NoError(t, err)
	byName := secgroups.AddServer(ctx, clients.compute, serverID, "partner").ExtractErr()
	require.NoError(t, secgroups.AddServer(ctx, clients.compute, serverID, partner.ID).ExtractErr())
	listed := listServerSecurityGroups(t, clients.compute, serverID)
	require.NoError(t, secgroups.RemoveServer(ctx, clients.compute, serverID, partner.ID).ExtractErr())
	booted, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "shared", ImageRef: fixtureImageID, FlavorRef: "1", SecurityGroups: []string{partner.ID},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, booted.ID, "ACTIVE")
	attached := serverPorts(t, clients.network, booted.ID)
	_, createByName := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "named", ImageRef: fixtureImageID, FlavorRef: "1", SecurityGroups: []string{"partner"},
	}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(hidden, http.StatusNotFound), "%v", hidden)
	assert.True(t, gophercloud.ResponseCodeIs(byName, http.StatusNotFound), "%v", byName)
	require.Len(t, listed, 2)
	assert.ElementsMatch(t, []string{"default", "partner"}, []string{listed[0].Name, listed[1].Name})
	require.Len(t, attached, 1)
	assert.Equal(t, []string{partner.ID}, attached[0].SecurityGroups)
	assert.True(t, gophercloud.ResponseCodeIs(createByName, http.StatusBadRequest), "%v", createByName)
}

func TestAdminAddsAnotherProjectsSecurityGroupByID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	other := createGrantProject(t, instance, admin, "group-owner", "default")
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	partner, err := groups.Create(ctx, adminNetworkClient(t, instance.URL, admin),
		groups.CreateOpts{Name: "partner", ProjectID: other}).Extract()
	require.NoError(t, err)
	action := computePath + "/servers/" + serverID + "/action"
	auth := map[string]string{"X-Auth-Token": admin}

	nameStatus, _, named := request(t, instance, http.MethodPost, action,
		`{"addSecurityGroup":{"name":"partner"}}`, auth)
	idStatus, _, added := request(t, instance, http.MethodPost, action,
		`{"addSecurityGroup":{"name":"`+partner.ID+`"}}`, auth)

	assert.Equal(t, http.StatusNotFound, nameStatus, "%s", named)
	assert.Equal(t, http.StatusAccepted, idStatus, "%s", added)
	attached := serverPorts(t, clients.network, serverID)
	require.Len(t, attached, 1)
	assert.Contains(t, attached[0].SecurityGroups, partner.ID)
}
