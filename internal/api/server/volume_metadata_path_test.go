package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Metadata collections have no dedicated volume helper in Gophercloud v2.15.0.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volume_metadata.py#L61-L144
func TestServiceClientUsesEncodedVolumeMetadataWithoutConsumingDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	attachment, err := volumeattach.Create(ctx, clients.compute, fixtureServerID,
		volumeattach.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	baseline, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.Equal(t, "in-use", baseline.Status)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/volume/volumes/" + fixtureVolumeID
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	encoded := strings.Replace(fixtureVolumeID, "-", "%2D", 1)
	metadataURL := clients.volume.ServiceURL("volumes", encoded, "metadata")
	type envelope struct {
		Metadata map[string]string `json:"metadata"`
	}
	call := func(method, path string, fields map[string]string) map[string]string {
		t.Helper()
		var result envelope
		var response *http.Response
		var err error
		opts := &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}}
		switch method {
		case http.MethodGet:
			response, err = clients.volume.Get(ctx, path, &result, opts)
		case http.MethodPut:
			response, err = clients.volume.Put(ctx, path, envelope{fields}, &result, opts)
		case http.MethodPost:
			response, err = clients.volume.Post(ctx, path, envelope{fields}, &result, opts)
		}
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, response.StatusCode)
		requireJSON(t, response.Header)
		return result.Metadata
	}
	assert.Equal(t, map[string]string{}, call(http.MethodGet, metadataURL, nil))
	initial := map[string]string{"team/owner": "old%2Fvalue", "drop": "old"}
	assert.Equal(t, initial, call(http.MethodPut, metadataURL, initial))
	merged := map[string]string{"team/owner": "new%2Fvalue", "drop": "old", "added": "yes"}
	assert.Equal(t, merged, call(http.MethodPost, metadataURL,
		map[string]string{"team/owner": "new%2Fvalue", "added": "yes"}))
	finalFields := map[string]string{"team/owner": "final%2Fvalue", "added": "yes"}
	assert.Equal(t, finalFields, call(http.MethodPut, metadataURL, finalFields))
	canonicalURL := clients.volume.ServiceURL("volumes", fixtureVolumeID, "metadata")
	assert.Equal(t, finalFields, call(http.MethodGet, canonicalURL, nil))
	want := *baseline
	want.Metadata = finalFields
	pages, err := volumes.List(clients.volume, nil).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Equal(t, []volumes.Volume{want}, listed)

	_, err = volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	status, _, body := request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, current)
	retained, err := volumeattach.Get(ctx, clients.compute, fixtureServerID, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, attachment, retained)
}

func TestEncodedVolumeMetadataPathsPreserveWireValidationAndOwnership(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	projectID := volumeProjectID(t, provider)
	encoded := strings.Replace(fixtureVolumeID, "-", "%2D", 1)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, id := range []string{fixtureVolumeID, encoded} {
		t.Run(id, func(t *testing.T) {
			path := volumePath + "/" + projectID + "/volumes/" + id + "/metadata"
			canonical := volumePath + "/" + projectID + "/volumes/" + fixtureVolumeID + "/metadata"
			status, _, body := request(t, instance, http.MethodPut, canonical, `{"metadata":{}}`, auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			for _, operation := range []struct {
				method, payload, expected string
			}{
				{http.MethodGet, "", `{"metadata":{}}`},
				{http.MethodPut, `{"metadata":{"team/owner":"literal%2Fvalue"}}`, `{"metadata":{"team/owner":"literal%2Fvalue"}}`},
				{http.MethodPost, `{"metadata":{"added":"value%2Dpart"}}`, `{"metadata":{"team/owner":"literal%2Fvalue","added":"value%2Dpart"}}`},
			} {
				status, headers, body := request(t, instance, operation.method, path, operation.payload, auth)
				if assert.Equal(t, http.StatusOK, status, "%s: %s", operation.method, body) {
					requireJSON(t, headers)
					assert.JSONEq(t, operation.expected, string(body))
				}
			}
			status, _, body = request(t, instance, http.MethodPut, path,
				`{"metadata":{"team%2Fowner":"not a decoded key"}}`, auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, `{"metadata":{"team/owner":"literal%2Fvalue","added":"value%2Dpart"}}`, string(body))
		})
	}
	for _, id := range []string{strings.Replace(fixtureVolumeID, "-", "%252D", 1), "missing%2Dvolume"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPost} {
			payload := ""
			if method != http.MethodGet {
				payload = `{"metadata":{"key":"value"}}`
			}
			status, _, body := request(t, instance, method,
				volumePath+"/"+projectID+"/volumes/"+id+"/metadata", payload, auth)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	for _, denied := range []struct {
		token, project string
		status         int
	}{
		{"", projectID, http.StatusUnauthorized}, {"invalid", projectID, http.StatusUnauthorized},
		{unscoped.Token(), projectID, http.StatusBadRequest},
		{second.Token(), volumeProjectID(t, second), http.StatusNotFound},
	} {
		path := fmt.Sprintf("%s/%s/volumes/%s/metadata", volumePath, denied.project, encoded)
		status, _, body := request(t, instance, http.MethodGet, path, "",
			map[string]string{"X-Auth-Token": denied.token})
		assert.Equal(t, denied.status, status, "%s", body)
	}
}
