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

func TestGophercloudManagesSnapshotWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	created, err := snapshots.Create(ctx, clients.volume, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "original", Metadata: map[string]string{"source": "snapshot-path"},
	}).Extract()
	require.NoError(t, err)
	escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])

	baseline, err := snapshots.Get(ctx, clients.volume, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, created.ID, baseline.ID)
	assert.Equal(t, "creating", baseline.Status)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := snapshotControlPath(created.ID, "unavailable-detail")
	status, _, body := request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	name, description := "literal%31-snapshot", "literal%32-description"
	updated, err := snapshots.Update(ctx, clients.volume, escaped, snapshots.UpdateOpts{Name: &name, Description: &description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, updated.ID)
	assert.Equal(t, name, updated.Name)
	assert.Equal(t, description, updated.Description)
	assert.Equal(t, baseline.UpdatedAt, updated.UpdatedAt)
	pages, err := snapshots.ListDetail(clients.volume, snapshots.ListOpts{Status: "creating"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, name, listed[0].Name)
	assert.Equal(t, description, listed[0].Description)
	assert.Equal(t, baseline.Metadata, listed[0].Metadata)
	_, err = snapshots.Get(ctx, clients.volume, escaped).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := snapshots.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, listed[0], *recovered)
	assert.Equal(t, "creating", recovered.Status)
	assert.Equal(t, "0%", recovered.Progress)
	require.False(t, recovered.UpdatedAt.IsZero())
	status, _, body = request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "complete-create"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	available, err := snapshots.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	assert.Equal(t, "100%", available.Progress)
	assert.Equal(t, name, available.Name)
	assert.Equal(t, description, available.Description)

	require.NoError(t, snapshots.Delete(ctx, clients.volume, escaped).ExtractErr())

	_, err = snapshots.Get(ctx, clients.volume, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L57-L77
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L235-L260
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/snapshots.py#L45-L68
func TestCinderSnapshotRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			clients := newBootClients(t, instance)
			created, err := snapshots.Create(t.Context(), clients.volume, snapshots.CreateOpts{
				VolumeID: fixtureVolumeID, Name: "before", Description: "retained",
			}).Extract()
			require.NoError(t, err)
			escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])
			prefix := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots/"
			canonical, encoded := prefix+created.ID, prefix+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload, code := "", http.StatusOK
			if method == http.MethodPut {
				payload = `{"snapshot":{"name":"wire%31-name","description":"literal%32"}}`
			}
			if method == http.MethodDelete {
				status, headers, body := request(t, instance, method, canonical, "", auth)
				requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				status, headers, body = request(t, instance, method, encoded, "", auth)
				requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				status, _, body = request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "complete-create"), "",
					map[string]string{"X-SandStack-Admin-Token": adminToken})
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				code = http.StatusAccepted
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token, kind string
				status            int
			}{
				{encoded, "", "unauthorized", http.StatusUnauthorized},
				{encoded, "invalid-token", "unauthorized", http.StatusUnauthorized},
				{volumePath + "/" + volumeProjectID(t, second) + "/snapshots/" + escaped, second.Token(), "itemNotFound", http.StatusNotFound},
				{encoded, unscoped.Token(), "forbidden", http.StatusForbidden},
				{prefix + "%25" + escaped[1:], provider.Token(), "itemNotFound", http.StatusNotFound},
			} {
				status, headers, body := request(t, instance, method, denied.path, payload,
					map[string]string{"X-Auth-Token": denied.token})
				requireNovaFault(t, denied.status, denied.kind, status, headers, body)
			}
			if method == http.MethodPut {
				for _, invalid := range []string{`{"snapshot":{}}`, `{"snapshot":{"name":1}}`} {
					status, headers, body := request(t, instance, method, encoded, invalid, auth)
					requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				}
			}

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			require.Equal(t, code, status, "%s", body)
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				assert.Empty(t, body)
				status, headers, body = request(t, instance, http.MethodGet, canonical, "", auth)
				requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
				return
			}
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			var changed struct {
				Snapshot map[string]json.RawMessage `json:"snapshot"`
			}
			require.NoError(t, json.Unmarshal(body, &changed))
			assert.JSONEq(t, fmt.Sprintf("%q", created.ID), string(changed.Snapshot["id"]))
			assert.JSONEq(t, `"wire%31-name"`, string(changed.Snapshot["name"]))
			assert.JSONEq(t, `"literal%32"`, string(changed.Snapshot["description"]))
			status, _, body = request(t, instance, method, encoded, `{"snapshot":{"name":null,"description":null}}`, auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			require.NoError(t, json.Unmarshal(body, &changed))
			assert.JSONEq(t, `null`, string(changed.Snapshot["name"]))
			assert.JSONEq(t, `null`, string(changed.Snapshot["description"]))
		})
	}
}
