package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var novaDefaultQuotaSet = quotasets.QuotaSet{
	FixedIPs: -1, FloatingIPs: -1, InjectedFileContentBytes: 10240, InjectedFilePathBytes: 255,
	InjectedFiles: 5, KeyPairs: 100, MetadataItems: 128, RAM: 51200, SecurityGroupRules: -1,
	SecurityGroups: -1, Cores: 20, Instances: 10, ServerGroups: 10, ServerGroupMembers: 10,
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L117-L257
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1134-L1230
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/quotasets/requests.go
func TestGophercloudAdministratorLimitsMemberWithQuotaSet(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	projectID := tokenProjectID(t, authenticate(t, instance))
	admin := adminComputeClient(t, instance, "")
	instances, cores := 1, 4

	before, err := quotasets.Get(ctx, admin, projectID).Extract()
	require.NoError(t, err)
	expected := novaDefaultQuotaSet
	expected.ID = projectID
	assert.Equal(t, &expected, before)

	updated, err := quotasets.Update(ctx, admin, projectID, quotasets.UpdateOpts{
		Instances: &instances, Cores: &cores,
	}).Extract()
	require.NoError(t, err)
	limited := novaDefaultQuotaSet
	limited.Instances, limited.Cores = 1, 4
	assert.Equal(t, &limited, updated)

	detail, err := quotasets.GetDetail(ctx, admin, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, projectID, detail.ID)
	assert.Equal(t, quotasets.QuotaDetail{InUse: 1, Limit: 1}, detail.Instances)
	assert.Equal(t, quotasets.QuotaDetail{InUse: 1, Limit: 4}, detail.Cores)
	assert.Equal(t, quotasets.QuotaDetail{InUse: 512, Limit: 51200}, detail.RAM)

	_, err = servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "refused", ImageRef: fixtureImageID, FlavorRef: "1",
	}, nil).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.Contains(t, err.Error(), "Quota exceeded for instances: Requested 1, but already used 1 of 1 instances")

	require.NoError(t, quotasets.Delete(ctx, admin, projectID).Err)
	after, err := quotasets.Get(ctx, admin, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &expected, after)
	serverID := bootImageServer(t, clients.compute, "accepted", fixtureImageID)
	assert.NotEmpty(t, serverID)
}
