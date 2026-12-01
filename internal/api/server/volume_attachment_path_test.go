package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesAttachmentsWithEscapedPathIDs(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	escapedServer := "%64" + fixtureServerID[1:]
	escapedVolume := "%37" + fixtureVolumeID[1:]
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+fixtureServerID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	created, err := volumeattach.Create(ctx, clients.compute, escapedServer,
		volumeattach.CreateOpts{VolumeID: fixtureVolumeID, Device: "/dev/vdc"}).Extract()

	require.NoError(t, err)
	assert.Equal(t, &volumeattach.VolumeAttachment{
		ID: fixtureVolumeID, VolumeID: fixtureVolumeID, ServerID: fixtureServerID, Device: "/dev/vdc",
	}, created)
	pages, err := volumeattach.List(clients.compute, escapedServer).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumeattach.ExtractVolumeAttachments(pages)
	require.NoError(t, err)
	assert.Equal(t, []volumeattach.VolumeAttachment{*created}, listed)
	shown, err := volumeattach.Get(ctx, clients.compute, escapedServer, escapedVolume).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, shown)
	inUse, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "in-use", inUse.Status)
	require.Len(t, inUse.Attachments, 1)
	assert.Equal(t, fixtureVolumeID, inUse.Attachments[0].ID)
	assert.NotEmpty(t, inUse.Attachments[0].AttachmentID)
	assert.NotEqual(t, fixtureVolumeID, inUse.Attachments[0].AttachmentID)
	require.NoError(t, volumeattach.Delete(ctx, clients.compute, escapedServer, escapedVolume).ExtractErr())
	available, err := volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	assert.Empty(t, available.Attachments)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	_, err = servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/volume_attachments.py#L53-L61
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/volume_attachments.py#L152-L164
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/volume_attachments.py#L394-L404
func TestNovaAttachmentRoutesDecodePathIDsOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	canonical := computePath + "/servers/" + fixtureServerID + "/os-volume_attachments"
	escapedServer := "%64" + fixtureServerID[1:]
	escapedVolume := "%37" + fixtureVolumeID[1:]
	payload := fmt.Sprintf(`{"volumeAttachment":{"volumeId":%q,"device":"/dev/vdc"}}`, fixtureVolumeID)
	attachment := fmt.Sprintf(`{"id":%q,"volumeId":%q,"serverId":%q,"device":"/dev/vdc"}`,
		fixtureVolumeID, fixtureVolumeID, fixtureServerID)
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, provider)} {
		for _, operation := range []string{"create", "list", "get", "delete"} {
			t.Run(prefix+" "+operation, func(t *testing.T) {
				if operation != "create" {
					status, _, body := request(t, instance, http.MethodPost, canonical, payload, auth)
					require.Equal(t, http.StatusOK, status, "%s", body)
				}
				t.Cleanup(func() {
					err := volumeattach.Delete(ctx, clients.compute, fixtureServerID, fixtureVolumeID).ExtractErr()
					if !gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
						assert.NoError(t, err)
					}
				})
				path := prefix + "/servers/" + escapedServer + "/os-volume_attachments"
				method, requestBody, expected, code := http.MethodGet, "", `{"volumeAttachments":[`+attachment+`]}`, http.StatusOK
				switch operation {
				case "create":
					method, requestBody, expected = http.MethodPost, payload, `{"volumeAttachment":`+attachment+`}`
				case "get":
					path += "/" + escapedVolume
					expected = `{"volumeAttachment":` + attachment + `}`
				case "delete":
					path += "/" + escapedVolume
					method, expected, code = http.MethodDelete, "", http.StatusAccepted
				}

				status, headers, body := request(t, instance, method, path, requestBody, auth)

				require.Equal(t, code, status, "%s", body)
				if expected == "" {
					assert.Empty(t, body)
				} else {
					requireJSON(t, headers)
					assert.JSONEq(t, expected, string(body))
				}
			})
		}
	}
	status, _, body := request(t, instance, http.MethodPost, canonical,
		fmt.Sprintf(`{"volumeAttachment":{"volumeId":%q}}`, escapedVolume), auth)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"volumeAttachments":[]}`, string(body))
	status, _, body = request(t, instance, http.MethodPost, canonical, payload, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	encodedPath := computePath + "/servers/" + escapedServer + "/os-volume_attachments"
	for _, rejected := range []struct {
		method, path, payload, token, kind string
		status                             int
	}{
		{http.MethodGet, computePath + "/servers/%2564" + fixtureServerID[1:] + "/os-volume_attachments", "", provider.Token(), "itemNotFound", http.StatusNotFound},
		{http.MethodGet, encodedPath + "/%2537" + fixtureVolumeID[1:], "", provider.Token(), "itemNotFound", http.StatusNotFound},
		{http.MethodGet, encodedPath, "", "invalid-token", "unauthorized", http.StatusUnauthorized},
		{http.MethodGet, encodedPath, "", second.Token(), "itemNotFound", http.StatusNotFound},
		{http.MethodGet, encodedPath, "", unscoped.Token(), "forbidden", http.StatusForbidden},
		{http.MethodGet, encodedPath + "?limit=1", "", provider.Token(), "badRequest", http.StatusBadRequest},
		{http.MethodDelete, encodedPath + "/" + escapedVolume, `{}`, provider.Token(), "badRequest", http.StatusBadRequest},
	} {
		status, headers, body := request(t, instance, rejected.method, rejected.path, rejected.payload,
			map[string]string{"X-Auth-Token": rejected.token})
		requireNovaFault(t, rejected.status, rejected.kind, status, headers, body)
	}
	status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"volumeAttachments":[`+attachment+`]}`, string(body))
}
