package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesSnapshotMetadataWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	initial := map[string]string{"source/key": "retained", "keep": "old"}
	created, err := snapshots.Create(ctx, clients.volume, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Metadata: initial,
	}).Extract()
	require.NoError(t, err)
	baseline, err := snapshots.Get(ctx, clients.volume, created.ID).Extract()
	require.NoError(t, err)
	escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])
	metadataURL := clients.volume.ServiceURL("snapshots", escaped, "metadata")
	type envelope struct {
		Metadata map[string]string `json:"metadata"`
	}
	var read envelope

	_, err = clients.volume.Get(ctx, metadataURL, &read, nil)

	require.NoError(t, err)
	assert.Equal(t, initial, read.Metadata)
	status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "unavailable-detail"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var merged envelope
	_, err = clients.volume.Post(ctx, metadataURL, envelope{Metadata: map[string]string{"added": "literal%2Fvalue"}},
		&merged, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"source/key": "retained", "keep": "old", "added": "literal%2Fvalue"}, merged.Metadata)
	replaced, err := snapshots.UpdateMetadata(ctx, clients.volume, escaped, snapshots.UpdateMetadataOpts{
		Metadata: map[string]any{"replacement": "literal%31value"},
	}).ExtractMetadata()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"replacement": "literal%31value"}, replaced)
	for _, id := range []string{created.ID, escaped} {
		var current envelope
		_, err := clients.volume.Get(ctx, clients.volume.ServiceURL("snapshots", id, "metadata"), &current, nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"replacement": "literal%31value"}, current.Metadata)
	}
	var unchanged envelope
	_, err = clients.volume.Post(ctx, metadataURL, envelope{Metadata: map[string]string{}}, &unchanged,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"replacement": "literal%31value"}, unchanged.Metadata)
	pages, err := snapshots.ListDetail(clients.volume, nil).AllPages(ctx)
	require.NoError(t, err)
	listed, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, unchanged.Metadata, listed[0].Metadata)
	var cleared envelope
	_, err = clients.volume.Put(ctx, metadataURL, envelope{Metadata: map[string]string{}}, &cleared,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{}, cleared.Metadata)
	_, err = snapshots.Get(ctx, clients.volume, escaped).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := snapshots.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, recovered.ID)
	assert.Equal(t, baseline.Status, recovered.Status)
	assert.Equal(t, baseline.VolumeID, recovered.VolumeID)
	assert.Equal(t, baseline.Size, recovered.Size)
	assert.Equal(t, baseline.CreatedAt, recovered.CreatedAt)
	assert.Equal(t, baseline.UpdatedAt, recovered.UpdatedAt)
	assert.Equal(t, map[string]string{}, recovered.Metadata)
}

// The metadata endpoint has a narrower key schema than snapshot creation.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshot_metadata.py#L35-L59
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshot_metadata.py#L81-L101
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/snapshot_metadata.py#L15-L53
func TestCinderSnapshotMetadataRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			clients := newBootClients(t, instance)
			created, err := snapshots.Create(t.Context(), clients.volume, snapshots.CreateOpts{
				VolumeID: fixtureVolumeID, Metadata: map[string]string{"source/key": "retained", "keep": "original"},
			}).Extract()
			require.NoError(t, err)
			escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])
			prefix := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots/"
			canonical, encoded := prefix+created.ID+"/metadata", prefix+escaped+"/metadata"
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload, expected := `{"metadata":{"added":"literal%31value"}}`, `{"metadata":{"added":"literal%31value"}}`
			if method == http.MethodGet {
				payload, expected = "", `{"metadata":{"source/key":"retained","keep":"original"}}`
			}
			if method == http.MethodPost {
				expected = `{"metadata":{"source/key":"retained","keep":"original","added":"literal%31value"}}`
			}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token, kind string
				status            int
			}{
				{encoded, "", "unauthorized", http.StatusUnauthorized},
				{encoded, "invalid-token", "unauthorized", http.StatusUnauthorized},
				{volumePath + "/" + volumeProjectID(t, second) + "/snapshots/" + escaped + "/metadata", second.Token(), "itemNotFound", http.StatusNotFound},
				{encoded, unscoped.Token(), "forbidden", http.StatusForbidden},
				{prefix + "%25" + escaped[1:] + "/metadata", provider.Token(), "itemNotFound", http.StatusNotFound},
			} {
				status, headers, body := request(t, instance, method, denied.path, payload,
					map[string]string{"X-Auth-Token": denied.token})
				requireNovaFault(t, denied.status, denied.kind, status, headers, body)
			}
			if method != http.MethodGet {
				for _, invalid := range []string{
					`{"metadata":{"source/key":"cannot change"}}`, `{"metadata":{"keep":null}}`,
					`{"metadata":{"keep":1}}`, `{"metadata":{"keep":"changed"},"extra":true}`,
				} {
					status, headers, body := request(t, instance, method, encoded, invalid, auth)
					requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				}
			}
			status, _, body := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, `{"metadata":{"source/key":"retained","keep":"original"}}`, string(body))

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			assert.JSONEq(t, expected, string(body))
			var envelope map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &envelope))
			assert.Len(t, envelope, 1)
			status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, expected, string(body))
		})
	}
}
