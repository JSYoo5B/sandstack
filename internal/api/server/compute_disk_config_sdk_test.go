package server_test

import (
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRebuildUsesCurrentImageAutomaticDiskConfiguration(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	baseline, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", baseline.Status)
	require.Equal(t, fixtureImageID, baseline.Image["id"])
	imageBaseline, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	wantImage := *imageBaseline
	wantImage.Properties = maps.Clone(imageBaseline.Properties)
	if wantImage.Properties == nil {
		wantImage.Properties = make(map[string]any)
	}
	listActions := func() []instanceactions.InstanceAction {
		t.Helper()
		pages, err := instanceactions.List(compute, fixtureServerID, nil).AllPages(t.Context())
		require.NoError(t, err)
		actions, err := instanceactions.ExtractInstanceActions(pages)
		require.NoError(t, err)
		return actions
	}
	actionsBefore := listActions()
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	patch := func(op images.UpdateOp, value string) {
		t.Helper()
		current, err := images.Update(t.Context(), client, fixtureImageID, images.UpdateOpts{
			images.UpdateImageProperty{Op: op, Name: "auto_disk_config", Value: value},
		}).Extract()
		require.NoError(t, err)
		if op == images.RemoveOp {
			delete(wantImage.Properties, "auto_disk_config")
		} else {
			wantImage.Properties["auto_disk_config"] = value
		}
		wantImage.UpdatedAt = current.UpdatedAt
		assert.Equal(t, &wantImage, current)
	}
	patch(images.AddOp, "\u001cdisabled\u001f")
	_, err = servers.Rebuild(t.Context(), compute, fixtureServerID, servers.RebuildOpts{
		ImageRef: fixtureImageID, DiskConfig: servers.Auto,
	}).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.ErrorContains(t, err, "Requested image "+fixtureImageID+" has automatic disk resize disabled.")
	unchanged, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, unchanged)
	assert.Equal(t, actionsBefore, listActions())
	completed := 0
	rebuild := func(requested, expected servers.DiskConfig) {
		t.Helper()
		previousActions := listActions()
		response, err := servers.Rebuild(t.Context(), compute, fixtureServerID, servers.RebuildOpts{
			ImageRef: fixtureImageID, DiskConfig: requested,
		}).Extract()
		require.NoError(t, err)
		assert.Equal(t, expected, response.DiskConfig)
		current, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
		require.NoError(t, err)
		want := *baseline
		want.DiskConfig = expected
		want.Updated = current.Updated
		want.LaunchedAt = current.LaunchedAt
		assert.Equal(t, &want, current)
		completed++
		actions := listActions()
		require.Len(t, actions, len(actionsBefore)+completed)
		assert.Equal(t, "rebuild", actions[0].Action)
		assert.Equal(t, fixtureServerID, actions[0].InstanceUUID)
		assert.Empty(t, actions[0].Message)
		assert.Equal(t, previousActions, actions[1:])
	}
	rebuild(servers.Manual, servers.Manual)
	patch(images.ReplaceOp, "DİSABLED")
	rebuild(servers.Auto, servers.Auto)
	patch(images.ReplaceOp, "\u001cYES\u001f")
	rebuild("", servers.Auto)
	patch(images.RemoveOp, "")
	rebuild("", servers.Manual)
	_, err = images.Get(t.Context(), client, fixtureImageID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantImage, recovered)
}
