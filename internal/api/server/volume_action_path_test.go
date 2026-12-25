package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_actions.py#L271-L333
func TestGophercloudMutatesEncodedVolumeActionsWithoutConsumingDetailFailure(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	id := createBootableVolume(t, instance, clients.volume)
	encoded := strings.Replace(id, "-", "%2D", 1)
	ctx := t.Context()
	baseline, err := volumes.Get(ctx, clients.volume, id).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/volume/volumes/" + id
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	require.NoError(t, volumes.SetBootable(ctx, clients.volume, encoded, volumes.BootableOpts{Bootable: false}).ExtractErr())
	require.NoError(t, volumes.ChangeType(ctx, clients.volume, encoded,
		volumes.ChangeTypeOpts{NewType: "__DEFAULT__", MigrationPolicy: volumes.MigrationPolicyNever}).ExtractErr())
	require.NoError(t, volumes.ExtendSize(ctx, clients.volume, encoded, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr())
	status, _, body := request(t, instance, http.MethodPut, volumeExtensionControl(id, "complete-extend"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	pages, err := volumes.List(clients.volume, volumes.ListOpts{Name: "root"}).AllPages(ctx)
	require.NoError(t, err)
	live, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	require.Len(t, live, 1)
	assert.Equal(t, id, live[0].ID)
	assert.Equal(t, "available", live[0].Status)
	assert.Equal(t, 2, live[0].Size)
	assert.Equal(t, "__DEFAULT__", live[0].VolumeType)
	assert.Equal(t, "false", live[0].Bootable)

	_, err = volumes.Get(ctx, clients.volume, id).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := volumes.Get(ctx, clients.volume, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	status, _, body = request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := volumes.Get(ctx, clients.volume, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, &live[0], current)
}

func TestVolumeActionPathsDecodeOnlyTheVolumeID(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	imageClient := newSnapshotImageClient(t, provider)
	project := volumeProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	ctx := t.Context()
	operations := []struct {
		name, payload string
		status        int
	}{
		{"bootable", `{"os-set_bootable":{"bootable":false}}`, http.StatusOK},
		{"readonly", `{"os-update_readonly_flag":{"readonly":true}}`, http.StatusAccepted},
		{"retype", `{"os-retype":{"new_type":"__DEFAULT__","migration_policy":"never"}}`, http.StatusAccepted},
		{"extend", `{"os-extend":{"new_size":2}}`, http.StatusAccepted},
		{"image metadata", `{"os-show_image_metadata":{}}`, http.StatusOK},
		{"upload image", `{"os-volume_upload_image":{"image_name":"export%2Dimage"}}`, http.StatusAccepted},
	}
	for _, encode := range []bool{false, true} {
		id := createBootableVolume(t, instance, clients.volume)
		routeID := id
		if encode {
			routeID = strings.Replace(id, "-", "%2D", 1)
		}
		path := volumePath + "/" + project + "/volumes/" + routeID + "/action"
		for _, operation := range operations {
			status, headers, body := request(t, instance, http.MethodPost, path, operation.payload, auth)
			if !assert.Equal(t, operation.status, status, "%s (encoded %t): %s", operation.name, encode, body) {
				continue
			}
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			switch operation.name {
			case "extend":
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodPut, volumeExtensionControl(id, "complete-extend"), "", admin)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
			case "image metadata":
				var result struct {
					Metadata map[string]string `json:"metadata"`
				}
				require.NoError(t, json.Unmarshal(body, &result))
				assert.Equal(t, fixtureImageID, result.Metadata["image_id"])
			case "upload image":
				var decoded struct {
					Upload struct {
						ID        string `json:"id"`
						ImageID   string `json:"image_id"`
						ImageName string `json:"image_name"`
					} `json:"os-volume_upload_image"`
				}
				require.NoError(t, json.Unmarshal(body, &decoded))
				assert.Equal(t, id, decoded.Upload.ID)
				assert.Equal(t, "export%2Dimage", decoded.Upload.ImageName)
				image, err := images.Get(ctx, imageClient, decoded.Upload.ImageID).Extract()
				require.NoError(t, err)
				assert.Equal(t, images.ImageStatusActive, image.Status)
				assert.Equal(t, "export%2Dimage", image.Name)
			default:
				assert.Empty(t, body)
			}
		}
	}

	id := createBootableVolume(t, instance, clients.volume)
	encoded := strings.Replace(id, "-", "%2D", 1)
	path := volumePath + "/" + project + "/volumes/" + encoded + "/action"
	status, _, body := request(t, instance, http.MethodPost, path,
		`{"os-retype":{"new_type":"%5F_DEFAULT__"}}`, auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.Contains(t, string(body), "Volume type with name %5F_DEFAULT__ could not be found.")
	for _, unknown := range []string{strings.Replace(id, "-", "%252D", 1), "missing%2Dvolume"} {
		for _, operation := range operations {
			status, _, body := request(t, instance, http.MethodPost,
				volumePath+"/"+project+"/volumes/"+unknown+"/action", operation.payload, auth)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	for _, denied := range []struct {
		token, project string
		status         int
	}{
		{"", project, http.StatusUnauthorized}, {"invalid", project, http.StatusUnauthorized},
		{unscoped.Token(), project, http.StatusBadRequest},
		{second.Token(), volumeProjectID(t, second), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodPost,
			volumePath+"/"+denied.project+"/volumes/"+encoded+"/action", operations[0].payload,
			map[string]string{"X-Auth-Token": denied.token})
		assert.Equal(t, denied.status, status, "%s", body)
	}
	_, err := volumeattach.Create(ctx, clients.compute, fixtureServerID, volumeattach.CreateOpts{VolumeID: id}).Extract()
	require.NoError(t, err)
	for _, payload := range []string{operations[1].payload, operations[3].payload} {
		status, _, body := request(t, instance, http.MethodPost, path, payload, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
}
