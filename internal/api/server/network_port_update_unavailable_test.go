package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRetriesOneShotPortUpdateWithoutPartialMutation(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client := resources.service
	ctx := t.Context()
	fixedIP := func(ip string) []ports.IP {
		return []ports.IP{{SubnetID: resources.subnetID, IPAddress: ip}}
	}
	const originalIP, candidateIP = "10.66.0.2", "10.66.0.42"
	original, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Name: "before update", FixedIPs: fixedIP(originalIP),
	}).Extract()
	require.NoError(t, err)
	baseline, err := ports.Get(ctx, client, original.ID).Extract()
	require.NoError(t, err)
	require.True(t, baseline.AdminStateUp)
	other, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Name: "other port", FixedIPs: fixedIP("10.66.0.3"),
	}).Extract()
	require.NoError(t, err)

	control := "/_sandstack/network/ports/" + baseline.ID + "/unavailable-update"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	otherName := "the other port changed"
	updatedOther, err := ports.Update(ctx, client, other.ID, ports.UpdateOpts{Name: &otherName}).Extract()
	require.NoError(t, err)
	assert.Equal(t, otherName, updatedOther.Name)
	readWhileArmed, err := ports.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, readWhileArmed)
	pages, err := ports.List(client, ports.ListOpts{ID: baseline.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*baseline}, listed)

	newName, adminUp := "after retry", false
	update := ports.UpdateOpts{Name: &newName, AdminStateUp: &adminUp, FixedIPs: fixedIP(candidateIP)}
	_, err = ports.Update(ctx, client, baseline.ID, update).Extract()
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assertNetworkListUnavailable(t, response.Actual, response.ResponseHeader, response.Body)
	requestIDs := response.ResponseHeader.Values("X-Openstack-Request-Id")
	require.Len(t, requestIDs, 1)
	assert.NotEmpty(t, requestIDs[0])

	afterFailure, err := ports.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, afterFailure)
	_, err = ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, FixedIPs: fixedIP(originalIP),
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "original address allocation: %v", err)
	probe, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, FixedIPs: fixedIP(candidateIP),
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixedIP(candidateIP), probe.FixedIPs)
	require.NoError(t, ports.Delete(ctx, client, probe.ID).ExtractErr())

	retried, err := ports.Update(ctx, client, baseline.ID, update).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Name, want.AdminStateUp, want.FixedIPs = newName, adminUp, fixedIP(candidateIP)
	want.RevisionNumber++
	want.UpdatedAt = retried.UpdatedAt
	assert.Equal(t, &want, retried)
	persisted, err := ports.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, retried, persisted)
	reclaimed, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, FixedIPs: fixedIP(originalIP),
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixedIP(originalIP), reclaimed.FixedIPs)
}
