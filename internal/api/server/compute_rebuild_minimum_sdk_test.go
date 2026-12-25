package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3747-L3803
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L814-L815
func TestGophercloudRebuildChecksUpdatedMinimumRAMForSameImage(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	imageClient := imageClients(t, provider)[0]
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	baseline, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", baseline.Status)
	require.Equal(t, fixtureImageID, baseline.Image["id"])
	flavorID, ok := baseline.Flavor["id"].(string)
	require.True(t, ok)
	flavor, err := flavors.Get(t.Context(), compute, flavorID).Extract()
	require.NoError(t, err)
	imageBaseline, err := images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.NoError(t, err)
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
	raised, err := images.Update(t.Context(), imageClient, fixtureImageID, images.UpdateOpts{
		images.ReplaceImageMinRam{NewMinRam: flavor.RAM + 1},
	}).Extract()
	require.NoError(t, err)
	wantImage := *imageBaseline
	wantImage.MinRAMMegabytes, wantImage.UpdatedAt = flavor.RAM+1, raised.UpdatedAt
	assert.Equal(t, &wantImage, raised)

	_, err = servers.Rebuild(t.Context(), compute, fixtureServerID, servers.RebuildOpts{
		ImageRef: fixtureImageID,
	}).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.ErrorContains(t, err, "Flavor's memory is too small for requested image.")
	unchanged, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, unchanged)
	assert.Equal(t, actionsBefore, listActions())
	currentImage, err := images.Update(t.Context(), imageClient, fixtureImageID, images.UpdateOpts{
		images.ReplaceImageMinRam{NewMinRam: 0},
	}).Extract()
	require.NoError(t, err)
	wantImage.MinRAMMegabytes, wantImage.UpdatedAt = 0, currentImage.UpdatedAt
	assert.Equal(t, &wantImage, currentImage)

	rebuilt, err := servers.Rebuild(t.Context(), compute, fixtureServerID, servers.RebuildOpts{
		ImageRef: fixtureImageID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, fixtureServerID, rebuilt.ID)
	assert.Equal(t, baseline.Name, rebuilt.Name)
	assert.Equal(t, fixtureImageID, rebuilt.Image["id"])
	assert.NotEmpty(t, rebuilt.AdminPass)
	current, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	wantServer := *baseline
	wantServer.Updated = current.Updated
	wantServer.LaunchedAt = current.LaunchedAt
	assert.Equal(t, &wantServer, current)
	actionsAfter := listActions()
	require.Len(t, actionsAfter, len(actionsBefore)+1)
	assert.Equal(t, "rebuild", actionsAfter[0].Action)
	assert.Equal(t, fixtureServerID, actionsAfter[0].InstanceUUID)
	assert.Empty(t, actionsAfter[0].Message)
	assert.NotEmpty(t, actionsAfter[0].RequestID)
	assert.Equal(t, actionsBefore, actionsAfter[1:])

	// Both same-image lookups leave the independently armed metadata GET pending.
	_, err = images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, currentImage, recovered)
}
