package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRestoresAndDeletesBackupWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	created, err := backups.Create(ctx, clients.volume, backups.CreateOpts{VolumeID: fixtureVolumeID, Name: "path-backup"}).Extract()
	require.NoError(t, err)
	escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])

	creating, err := backups.Get(ctx, clients.volume, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, created.ID, creating.ID)
	assert.Equal(t, fixtureVolumeID, creating.VolumeID)
	assert.Equal(t, "creating", creating.Status)
	err = backups.Delete(ctx, clients.volume, escaped).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = backups.RestoreFromBackup(ctx, clients.volume, escaped, backups.RestoreOpts{}).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(action string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, backupControlPath(created.ID, action), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	control("complete-create")
	target, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{Size: 1, Name: "target%31-name"}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(target.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+target.ID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	restored, err := backups.RestoreFromBackup(ctx, clients.volume, escaped, backups.RestoreOpts{
		VolumeID: target.ID, Name: "ignored%32-name",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, created.ID, restored.BackupID)
	assert.Equal(t, target.ID, restored.VolumeID)
	assert.Equal(t, target.Name, restored.VolumeName)
	inProgress, err := backups.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, "restoring", inProgress.Status)
	pages, err := volumes.List(clients.volume, volumes.ListOpts{Status: "restoring-backup"}).AllPages(ctx)
	require.NoError(t, err)
	items, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, target.ID, items[0].ID)
	control("complete-restore")
	_, err = volumes.Get(ctx, clients.volume, target.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	available, err := volumes.Get(ctx, clients.volume, target.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	assert.Equal(t, target.Size, available.Size)
	ready, err := backups.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", ready.Status)

	require.NoError(t, backups.Delete(ctx, clients.volume, escaped).ExtractErr())

	_, err = backups.Get(ctx, clients.volume, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L51-L75
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L204-L237
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/backups.py#L80-L95
func TestCinderBackupRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			clients := newBootClients(t, instance)
			created, err := backups.Create(t.Context(), clients.volume, backups.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
			require.NoError(t, err)
			if method != http.MethodGet {
				status, _, body := request(t, instance, http.MethodPut, backupControlPath(created.ID, "complete-create"), "",
					map[string]string{"X-SandStack-Admin-Token": adminToken})
				require.Equal(t, http.StatusNoContent, status, "%s", body)
			}
			escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])
			prefix := volumePath + "/" + volumeProjectID(t, provider) + "/backups/"
			canonical, encoded := prefix+created.ID, prefix+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			payload, suffix, code := "", "", http.StatusOK
			if method == http.MethodPost {
				payload, suffix, code = `{"restore":{"name":"literal%31-restored"}}`, "/restore", http.StatusAccepted
			}
			if method == http.MethodDelete {
				code = http.StatusAccepted
			}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token, kind string
				status            int
			}{
				{encoded, "", "unauthorized", http.StatusUnauthorized},
				{encoded, "invalid-token", "unauthorized", http.StatusUnauthorized},
				{volumePath + "/" + volumeProjectID(t, second) + "/backups/" + escaped, second.Token(), "itemNotFound", http.StatusNotFound},
				{encoded, unscoped.Token(), "forbidden", http.StatusForbidden},
				{prefix + "%25" + escaped[1:], provider.Token(), "itemNotFound", http.StatusNotFound},
			} {
				status, headers, body := request(t, instance, method, denied.path+suffix, payload,
					map[string]string{"X-Auth-Token": denied.token})
				requireNovaFault(t, denied.status, denied.kind, status, headers, body)
			}
			if method == http.MethodPost {
				encodedVolume := "%37" + fixtureVolumeID[1:]
				status, headers, body := request(t, instance, method, encoded+suffix,
					fmt.Sprintf(`{"restore":{"volume_id":%q}}`, encodedVolume), auth)
				requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				assert.JSONEq(t, string(baseline), string(body))
			}

			status, headers, body := request(t, instance, method, encoded+suffix, payload, auth)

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
			var response struct {
				Restore struct {
					BackupID   string `json:"backup_id"`
					VolumeID   string `json:"volume_id"`
					VolumeName string `json:"volume_name"`
				} `json:"restore"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Equal(t, created.ID, response.Restore.BackupID)
			assert.Equal(t, "literal%31-restored", response.Restore.VolumeName)
			require.NotEmpty(t, response.Restore.VolumeID)
			assert.JSONEq(t, fmt.Sprintf(`{"restore":{"backup_id":%q,"volume_id":%q,"volume_name":"literal%%31-restored"}}`,
				created.ID, response.Restore.VolumeID), string(body))
		})
	}
}
