package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1425-L1490
func TestGophercloudSnapshotsEncodedLockedServerWithoutConsumingDetailFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "snapshot-path", fixtureImageID)
	encoded := strings.Replace(serverID, "-", "%2D", 1)
	ctx := t.Context()
	require.NoError(t, servers.Lock(ctx, clients.compute, serverID).ExtractErr())
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/compute/servers/" + serverID
	for _, path := range []string{"/_sandstack/compute/hold-images", control + "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	imageID, err := servers.CreateImage(ctx, clients.compute, encoded, servers.CreateImageOpts{
		Name: "snapshot%2Dname", Metadata: map[string]string{"purpose": "backup%2Fdata"},
	}).ExtractImageID()

	require.NoError(t, err)
	queued, err := images.Get(ctx, imageClient, imageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, queued.Status)
	assert.Equal(t, "snapshot%2Dname", queued.Name)
	assert.Equal(t, serverID, queued.Properties["instance_uuid"])
	assert.Equal(t, "backup%2Fdata", queued.Properties["purpose"])
	_, err = servers.CreateImage(ctx, clients.compute, encoded,
		servers.CreateImageOpts{Name: "second-image"}).ExtractImageID()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	status, _, body := request(t, instance, http.MethodPut, control+"/complete-image", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	active := waitForImage(t, imageClient, imageID)
	assert.Equal(t, images.ImageStatusActive, active.Status)
	assert.Equal(t, serverID, active.Properties["instance_uuid"])
	assert.Equal(t, fixtureImageID, active.Properties["base_image_ref"])
	assert.Equal(t, "snapshot%2Dname", active.Name)
	assert.Equal(t, "backup%2Fdata", active.Properties["purpose"])

	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	current, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, serverID, current.ID)
	assert.Nil(t, current.Locked)
	assert.Empty(t, current.TaskState)
	err = servers.Stop(ctx, clients.compute, encoded).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	assert.ErrorContains(t, err, "locked")
	actions := serverActionNames(t, clients.compute, encoded)
	require.NotEmpty(t, actions)
	assert.Equal(t, "createImage", actions[0])
}

func TestEncodedSnapshotPathsPreserveLocationAndGuardBoundaries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	prepareBootNetwork(t, clients.network)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	payload := `{"createImage":{"name":"wire%2Dsnapshot","metadata":{"purpose":"wire%2Fdata"}}}`
	for _, prefix := range []string{computePath, computePath + "/" + routerProjectID(t, provider)} {
		t.Run(prefix, func(t *testing.T) {
			serverID := bootImageServer(t, clients.compute, "snapshot-wire-path", fixtureImageID)
			encoded := strings.Replace(serverID, "-", "%2D", 1)
			path := prefix + "/servers/" + encoded + "/action"
			for _, denied := range []struct {
				token  string
				status int
			}{
				{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
				{second.Token(), http.StatusNotFound}, {unscoped.Token(), http.StatusForbidden},
			} {
				status, _, body := request(t, instance, http.MethodPost,
					computePath+"/servers/"+encoded+"/action", payload,
					map[string]string{"X-Auth-Token": denied.token})
				assert.Equal(t, denied.status, status, "%s", body)
			}
			for _, id := range []string{strings.Replace(serverID, "-", "%252D", 1), "missing%2Dserver"} {
				status, _, body := request(t, instance, http.MethodPost, prefix+"/servers/"+id+"/action", payload, auth)
				assert.Equal(t, http.StatusNotFound, status, "%s", body)
			}
			status, _, body := request(t, instance, http.MethodPost, path,
				`{"createImage":{"name":" invalid"}}`, auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			control := "/_sandstack/compute/servers/" + serverID + "/fault"
			status, _, body = request(t, instance, http.MethodPut, control, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			status, _, body = request(t, instance, http.MethodPost, path, payload, auth)
			assert.Equal(t, http.StatusConflict, status, "%s", body)
			status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)

			status, headers, body := request(t, instance, http.MethodPost, path, payload, auth)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			assert.Empty(t, body)
			assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
			location := headers.Get("Location")
			imagePrefix := instance.URL + "/image/images/"
			require.True(t, strings.HasPrefix(location, imagePrefix), "%s", location)
			imageID := strings.TrimPrefix(location, imagePrefix)
			assert.Regexp(t, `^[0-9a-f-]{36}$`, imageID)
			image, err := images.Get(t.Context(), imageClient, imageID).Extract()
			require.NoError(t, err)
			assert.Equal(t, images.ImageStatusActive, image.Status)
			assert.Equal(t, "wire%2Dsnapshot", image.Name)
			assert.Equal(t, "wire%2Fdata", image.Properties["purpose"])
			assert.Equal(t, serverID, image.Properties["instance_uuid"])
		})
	}
}
