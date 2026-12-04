package server_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unavailableImageDetailControl = "/_sandstack/image/images/" + fixtureImageID + "/unavailable-detail"

func TestGophercloudRetriesGlanceMetadataAfterOneTransientFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	ctx := t.Context()
	baseline, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, unavailableImageDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	pages, err := images.List(client, images.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, []images.Image{*baseline}, listed)
	reader, err := imagedata.Download(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	assert.Len(t, data, fixtureImageDataSize)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	volume, err := volumes.Create(ctx, storage, volumes.CreateOpts{Size: 1, ImageID: fixtureImageID}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(volume.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	ready, err := volumes.Get(ctx, storage, volume.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixtureImageID, ready.VolumeImageMetadata["image_id"])

	_, err = images.Get(ctx, client, fixtureImageID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	repeated, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated)
}

func TestGlanceMetadataTransientFailureWireAndControls(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	owner, consumer := clients[0], clients[1]
	ctx := t.Context()
	fixtureBaseline, err := images.Get(ctx, owner, fixtureImageID).Extract()
	require.NoError(t, err)
	private := images.ImageVisibilityPrivate
	created, err := images.Create(ctx, owner, images.CreateOpts{Name: "private-fault-target", Visibility: &private}).Extract()
	require.NoError(t, err)
	detail := imagesPath + "/" + created.ID
	control := "/_sandstack/image/images/" + created.ID + "/unavailable-detail"
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	baseline := string(body)
	for _, credentials := range []map[string]string{nil, {"X-SandStack-Admin-Token": provider.Token()}} {
		status, _, body = request(t, instance, http.MethodPut, control, "", credentials)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	_, err = images.Get(ctx, consumer, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = images.Get(ctx, owner, missingNetworkMarker).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	status, _, body = request(t, instance, http.MethodGet, detail, "", nil)
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, _, body = request(t, instance, http.MethodGet, detail, "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, control, "",
		map[string]string{"X-SandStack-Admin-Token": provider.Token()})
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)

	assert.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, glancePlainErrorType, headers.Get("Content-Type"))
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Empty(t, headers.Get("Retry-After"))
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	assert.Equal(t, "Image metadata is temporarily unavailable.", glanceErrorMessage(t, body))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	_, err = images.Get(ctx, owner, created.ID).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, images.Delete(ctx, owner, created.ID).ExtractErr())
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, control, "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		status, _, body = request(t, instance, method,
			"/_sandstack/image/images/"+missingNetworkMarker+"/unavailable-detail", "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	_, err = images.Get(ctx, owner, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	status, _, body = request(t, instance, http.MethodPut, unavailableImageDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = images.Get(ctx, owner, fixtureImageID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	fresh := imageClients(t, authenticate(t, instance))[0]
	reset, err := images.Get(ctx, fresh, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixtureBaseline, reset)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/utils.py#L44-L74
func TestSharedGlanceReaderConsumesOneMetadataFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownerProvider, consumerProvider := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, ownerProvider, consumerProvider)
	owner, consumer := clients[0], clients[1]
	ctx := t.Context()
	visibility := images.ImageVisibilityShared
	created, err := images.Create(ctx, owner, images.CreateOpts{Name: "shared-fault-target", Visibility: &visibility}).Extract()
	require.NoError(t, err)
	consumerID := tokenProjectID(t, consumerProvider)
	_, err = members.Create(ctx, owner, created.ID, consumerID).Extract()
	require.NoError(t, err)
	_, err = members.Update(ctx, consumer, created.ID, consumerID, members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(ctx, owner, created.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, err = images.Get(ctx, consumer, created.ID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	ownerRead, err := images.Get(ctx, owner, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, ownerRead)
	consumerRead, err := images.Get(ctx, consumer, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, consumerRead)
}
