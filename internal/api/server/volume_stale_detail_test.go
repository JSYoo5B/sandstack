package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const staleVolumeDetailControl = "/_sandstack/volume/volumes/" + fixtureVolumeID + "/stale-detail"

func staleVolumeClient(t *testing.T, provider *gophercloud.ProviderClient) *gophercloud.ServiceClient {
	t.Helper()
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	return client
}

func TestGophercloudObservesStaleCinderDetailAndCurrentMetadata(t *testing.T) {
	instance := startServer(t, "")
	client := staleVolumeClient(t, authenticate(t, instance))
	ctx := t.Context()
	baseline, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	type metadataEnvelope struct {
		Metadata map[string]string `json:"metadata"`
	}
	metadata := metadataEnvelope{Metadata: map[string]string{"view": "current"}}
	var updated metadataEnvelope
	_, err = client.Put(ctx, client.ServiceURL("volumes", fixtureVolumeID, "metadata"), metadata, &updated,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.Equal(t, metadata, updated)
	var readMetadata metadataEnvelope
	_, err = client.Get(ctx, client.ServiceURL("volumes", fixtureVolumeID, "metadata"), &readMetadata, nil)
	require.NoError(t, err)
	assert.Equal(t, metadata, readMetadata)
	pages, err := volumes.List(client, volumes.ListOpts{Status: "error"}).AllPages(ctx)
	require.NoError(t, err)
	current, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	require.Len(t, current, 1)
	assert.Equal(t, fixtureVolumeID, current[0].ID)
	assert.Equal(t, "error", current[0].Status)
	assert.Equal(t, metadata.Metadata, current[0].Metadata)
	for range 2 {
		shown, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
		require.NoError(t, err)
		assert.Equal(t, baseline, shown)
		status, _, body = request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, err = volumes.Get(ctx, client, fixtureVolumeID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	retried, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, retried)
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, staleVolumeDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
		shown, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
		require.NoError(t, err)
		assert.Equal(t, current[0], *shown)
	}
}

func TestCinderStaleDetailControlsAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	wrongAdmin := map[string]string{"X-SandStack-Admin-Token": provider.Token()}
	detail := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/" + fixtureVolumeID
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	baseline := string(body)
	for _, headers := range []map[string]string{nil, wrongAdmin} {
		status, _, body = request(t, instance, http.MethodPut, staleVolumeDetailControl, "", headers)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = request(t, instance, http.MethodPut, detail, `{"volume":{"name":"current-name"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, detail, `{"volume":{}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	current := string(body)
	status, _, body = request(t, instance, http.MethodDelete, staleVolumeDetailControl, "", wrongAdmin)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	missing := "/_sandstack/volume/volumes/" + missingVolumeMarker + "/stale-detail"
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, missing, "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s: %s", method, body)
	}
	status, _, body = request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	foreignDetail := volumePath + "/" + volumeProjectID(t, second) + "/volumes/" + fixtureVolumeID
	status, _, body = request(t, instance, http.MethodGet, foreignDetail, "",
		map[string]string{"X-Auth-Token": second.Token()})
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)
	requireJSON(t, headers)
	assert.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, staleVolumeDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, current, withoutVolumeTenant(t, body))
	status, _, body = request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	auth["X-Auth-Token"] = authenticate(t, instance).Token()
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))
}

func TestCinderVolumeTransferClearsCapturedDetail(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	donor := staleVolumeClient(t, primary)
	receiver := staleVolumeClient(t, second)
	ctx := t.Context()
	baseline, err := volumes.Get(ctx, donor, fixtureVolumeID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	name := "transferred-current-volume"
	_, err = volumes.Update(ctx, donor, fixtureVolumeID, volumes.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	transfer, err := transfers.Create(ctx, donor, transfers.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	stale, err := volumes.Get(ctx, donor, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	status, _, body = request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, err = transfers.Accept(ctx, receiver, transfer.ID, transfers.AcceptOpts{AuthKey: transfer.AuthKey}).Extract()

	require.NoError(t, err)
	_, err = volumes.Get(ctx, donor, fixtureVolumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = volumes.Get(ctx, receiver, fixtureVolumeID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	moved, err := volumes.Get(ctx, receiver, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", moved.Status)
	assert.Equal(t, name, moved.Name)
	assert.Equal(t, volumeProjectID(t, second), moved.TenantID)
	assert.Equal(t, fixtureUserID(t, second), moved.UserID)
	assert.NotEqual(t, baseline.TenantID, moved.TenantID)
}
