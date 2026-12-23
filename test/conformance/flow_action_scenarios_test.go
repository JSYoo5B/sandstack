package conformance

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func flowHeldActions(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	compute := fixture.client
	ctx := env.Ctx()
	var resizeFlavorID string
	env.Quietly(func() {
		resizeFlavorID = nextLargerFlavor(t, env, compute, fixture.flavorID)
	})
	env.Alias(resizeFlavorID, "resize-flavor")
	id := bootServer(t, env, fixture, env.Name("server"), nil)
	env.HoldActions()

	reboot := servers.RebootOpts{Type: servers.SoftReboot}
	require.NoError(t, servers.Reboot(ctx, compute, id, reboot).ExtractErr())
	rebooting := expectServerStatus(t, env, compute, id, "REBOOT")
	assert.Equal(t, "rebooting", rebooting.TaskState)
	assertStatusCode(t, servers.Stop(ctx, compute, id).ExtractErr(), http.StatusConflict)
	env.Complete(ServerAction, id)
	expectServerStatus(t, env, compute, id, "ACTIVE")

	rebuilt, err := servers.Rebuild(ctx, compute, id, servers.RebuildOpts{ImageRef: fixture.imageID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "REBUILD", rebuilt.Status)
	expectServerStatus(t, env, compute, id, "REBUILD")
	env.Complete(ServerAction, id)
	expectServerStatus(t, env, compute, id, "ACTIVE")

	require.NoError(t, servers.Resize(ctx, compute, id, servers.ResizeOpts{FlavorRef: resizeFlavorID}).ExtractErr())
	expectServerStatus(t, env, compute, id, "RESIZE")
	env.Complete(ServerFailure, id)
	kept := expectServerStatus(t, env, compute, id, "ACTIVE")
	assert.Equal(t, fixture.flavorID, kept.Flavor["id"])
	assert.Equal(t, "Error", actionNames(t, env, compute, id)[0].Message)
}
