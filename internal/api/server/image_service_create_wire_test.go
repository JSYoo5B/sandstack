package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unexpectedNovaFault = "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
	"and attach the Nova API log if possible.\n"

func listedImageCount(t *testing.T, client *gophercloud.ServiceClient) int {
	t.Helper()
	pages, err := images.List(client, images.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)
	return len(listed)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1448-L1474
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/create_backup.py#L73-L80
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3542-L3577
func TestNovaImageActionsRefusedByGlanceWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	token := clients.compute.ProviderClient.Token()
	imageClient := imageClients(t, clients.compute.ProviderClient)[0]
	action := "/servers/" + fixtureServerID + "/action"
	before := listedImageCount(t, imageClient)

	_, sdkErr := servers.CreateImage(t.Context(), clients.compute, fixtureServerID,
		servers.CreateImageOpts{Name: "snap", Metadata: map[string]string{"os_distro": "🐧"}}).ExtractImageID()
	assert.True(t, gophercloud.ResponseCodeIs(sdkErr, http.StatusBadRequest), "%v", sdkErr)
	for _, test := range []struct {
		body    string
		status  int
		kind    string
		message string
	}{
		{`{"createImage":{"name":"snap","metadata":{"os_distro":"🐧"}}}`, http.StatusBadRequest, "badRequest",
			"Os_Distro can't contain 4 byte unicode characters."},
		{`{"createBackup":{"name":"backup","backup_type":"🐧","rotation":1}}`,
			http.StatusInternalServerError, "computeFault", unexpectedNovaFault + "<class 'nova.exception.Invalid'>"},
	} {
		status, headers, body := computeVersionCall(t, instance, token, "2.1", http.MethodPost, action, test.body)
		requireNovaMessage(t, test.status, test.kind, test.message, status, headers, body)
	}

	assert.Equal(t, before, listedImageCount(t, imageClient))
	status, _, body := computeVersionCall(t, instance, token, "2.1", http.MethodGet,
		"/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"OS-EXT-STS:task_state":null`)
	status, _, body = computeVersionCall(t, instance, token, "2.1", http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), "createImage")
	assert.NotContains(t, string(body), "createBackup")
}

// Nova snapshots the volumes before it creates the image and does not delete them.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3732-L3777
func TestNovaVolumeBackedImageRefusalKeepsVolumeSnapshotsWire(t *testing.T) {
	server := bootVolumeBackedServer(t)

	status, headers, body := computeVersionCall(t, server.instance, server.token, "2.1", http.MethodPost,
		"/servers/"+server.id+"/action", `{"createImage":{"name":"db","metadata":{"note":"💾"}}}`)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Note can't contain 4 byte unicode characters.",
		status, headers, body)
	pages, err := snapshots.List(server.clients.volume, snapshots.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	taken, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)
	assert.Len(t, taken, 2)
	status, _, body = computeVersionCall(t, server.instance, server.token, "2.1", http.MethodGet,
		"/servers/"+server.id+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"createImage"`)
}

// Nova adds its own properties to the image once the server is already shelving.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4697-L4727
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/shelve.py#L51-L66
func TestNovaShelveRefusedByGlanceLeavesServerShelvingWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	call := func(token, method, path, body string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.1", method, path, body)
	}
	patchImage := func(operation string) {
		t.Helper()
		operations := make([]string, 125)
		for i := range operations {
			operations[i] = fmt.Sprintf(`{"op":%q,"path":"/crowd%d"%s}`, operation, i,
				map[string]string{"add": `,"value":"x"`}[operation])
		}
		status, body := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID,
			"["+strings.Join(operations, ",")+"]", member, map[string]string{"Content-Type": imagePatchMedia})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	patchImage("add")

	status, headers, body := call(member, http.MethodPost, server+"/action", `{"shelve":null}`)
	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		unexpectedNovaFault+"<class 'glanceclient.exc.HTTPOverLimit'>", status, headers, body)

	_, _, body = call(member, http.MethodGet, server, "")
	var stuck struct {
		Server struct {
			Status    string  `json:"status"`
			TaskState *string `json:"OS-EXT-STS:task_state"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &stuck))
	assert.Equal(t, "ACTIVE", stuck.Server.Status)
	require.NotNil(t, stuck.Server.TaskState)
	assert.Equal(t, "shelving", *stuck.Server.TaskState)
	_, _, body = call(member, http.MethodGet, server+"/os-instance-actions", "")
	assert.Contains(t, string(body), `"action":"shelve"`)
	status, _, body = call(member, http.MethodPost, server+"/action", `{"shelve":null}`)
	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), "task_state shelving")

	status, _, body = call(admin, http.MethodPost, server+"/action", `{"os-resetState":{"state":"active"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	patchImage("remove")
	status, _, body = call(member, http.MethodPost, server+"/action", `{"shelve":null}`)
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1508-L1528
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/volume_actions.py#L254-L268
func TestCinderUploadRefusedByGlanceRestoresVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	provider := authenticate(t, f.instance)
	clients := newBootClients(t, f.instance)
	imageClient := imageClients(t, provider)[0]
	before := listedImageCount(t, imageClient)

	_, sdkErr := volumes.UploadImage(t.Context(), clients.volume, fixtureVolumeID,
		volumes.UploadImageOpts{ImageName: "disk 💾"}).Extract()
	refused := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-volume_upload_image":{"image_name":"disk 💾"}}`, f.owner, http.StatusBadRequest)

	assert.True(t, gophercloud.ResponseCodeIs(sdkErr, http.StatusBadRequest), "%v", sdkErr)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Name can't contain 4 byte unicode characters."}}`,
		string(refused))
	assert.Equal(t, before, listedImageCount(t, imageClient))
	volume, err := volumes.Get(t.Context(), clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", volume.Status)
}
