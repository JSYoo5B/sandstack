package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type backupServer struct {
	actionEventServer
	member string
}

func newBackupServer(t *testing.T) backupServer {
	t.Helper()
	server := newActionEventServer(t)
	member, _ := primaryComputeToken(t, server.instance)
	return backupServer{server, member}
}

func (s backupServer) backup(t *testing.T, token, rotation string) string {
	t.Helper()
	status, _, body := computeVersionCall(t, s.instance, token, "2.45", http.MethodPost, "/servers/"+s.id+"/action",
		`{"createBackup":{"name":"nightly","backup_type":"daily","rotation":`+rotation+`}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		ImageID string `json:"image_id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	return created.ImageID
}

func (s backupServer) image(t *testing.T, id string) (int, map[string]any) {
	t.Helper()
	status, _, body := request(t, s.instance, http.MethodGet, imagesPath+"/"+id, "",
		map[string]string{"X-Auth-Token": s.admin})
	var image map[string]any
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal(body, &image))
	}
	return status, image
}

func (s backupServer) protect(t *testing.T, id string) {
	t.Helper()
	status, _, body := request(t, s.instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"replace","path":"/protected","value":true}]`, map[string]string{
			"X-Auth-Token": s.member, "Content-Type": "application/openstack-images-v2.1-json-patch",
		})
	require.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/create_backup.py#L88-L96
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/urlmap.py#L190-L203
func TestNovaBackupLocationNamesTheComputeImageWire(t *testing.T) {
	server := newBackupServer(t)

	status, headers, body := computeCall(t, server.instance, server.member, http.MethodPost,
		"/servers/"+server.id+"/action", `{"createBackup":{"name":"n","backup_type":"daily","rotation":1}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	location := headers.Get("Location")
	assert.Regexp(t, "^"+server.instance.URL+computePath+"/images/[0-9a-f-]{36}$", location)
	status, _, body = request(t, server.instance, http.MethodGet, location[len(server.instance.URL):], "",
		map[string]string{"X-Auth-Token": server.member})
	assert.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4769-L4791
func TestNovaBackupRotationSkipsProtectedImagesWire(t *testing.T) {
	server := newBackupServer(t)
	first := server.backup(t, server.member, "3")
	second := server.backup(t, server.member, "3")
	server.protect(t, first)

	third := server.backup(t, server.member, "1")

	for id, expected := range map[string]int{
		first: http.StatusOK, second: http.StatusNotFound, third: http.StatusOK,
	} {
		status, _ := server.image(t, id)
		assert.Equal(t, expected, status)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4758-L4764
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L588-L625
func TestNovaAdminBackupRotatesOwnerBackupsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	serverID, _ := bootSecondProjectServer(t, instance, "owned-elsewhere")
	server := backupServer{
		actionEventServer{instance: instance, id: serverID, admin: issueAdminToken(t, instance, "").ID},
		authenticateSecond(t, instance).Token(),
	}
	owned := server.backup(t, server.member, "2")

	taken := server.backup(t, server.admin, "1")
	kept := server.backup(t, server.member, "1")

	for id, expected := range map[string]int{
		owned: http.StatusNotFound, taken: http.StatusOK, kept: http.StatusOK,
	} {
		status, _ := server.image(t, id)
		assert.Equal(t, expected, status)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4587
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1274-L1283
func TestNovaHeldBackupRotatesAfterItsUploadWire(t *testing.T) {
	for _, test := range []struct {
		outcome           string
		oldKept, newFound int
	}{
		{"complete-image", http.StatusNotFound, http.StatusOK},
		{"fail-image", http.StatusOK, http.StatusNotFound},
	} {
		t.Run(test.outcome, func(t *testing.T) {
			server := newBackupServer(t)
			old := server.backup(t, server.member, "1")
			server.control(t, "/hold-images")

			held := server.backup(t, server.member, "1")

			status, _ := server.image(t, old)
			assert.Equal(t, http.StatusOK, status)
			_, queued := server.image(t, held)
			_, boot := server.image(t, fixtureImageID)
			assert.Equal(t, "queued", queued["status"])
			assert.Equal(t, boot["disk_format"], queued["disk_format"])
			assert.Equal(t, boot["container_format"], queued["container_format"])
			assert.NotNil(t, queued["disk_format"])

			server.control(t, "/servers/"+server.id+"/"+test.outcome)

			status, _ = server.image(t, old)
			assert.Equal(t, test.oldKept, status)
			status, _ = server.image(t, held)
			assert.Equal(t, test.newFound, status)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L302-L313
func TestNovaVolumeSnapshotMappingDropsTagWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, _ := primaryComputeToken(t, instance)
	status, _, body := computeVersionCall(t, instance, member, "2.42", http.MethodPost, "/servers",
		`{"server":{"name":"db","flavorRef":"1","networks":"auto","block_device_mapping_v2":[
		{"boot_index":0,"uuid":"`+fixtureImageID+`","source_type":"image","destination_type":"volume",
		"volume_size":1,"tag":"root","guest_format":"ext4","disk_bus":"scsi"}]}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	waitForServer(t, clients.compute, created.Server.ID, "ACTIVE")

	status, _, body = computeVersionCall(t, instance, member, "2.45", http.MethodPost,
		"/servers/"+created.Server.ID+"/action", `{"createImage":{"name":"snap"}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var snapshot struct {
		ImageID string `json:"image_id"`
	}
	require.NoError(t, json.Unmarshal(body, &snapshot))
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+snapshot.ImageID, "",
		map[string]string{"X-Auth-Token": member})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image struct {
		Mapping string `json:"block_device_mapping"`
	}
	require.NoError(t, json.Unmarshal(body, &image))
	var mappings []map[string]any
	require.NoError(t, json.Unmarshal([]byte(image.Mapping), &mappings))
	root := mappings[len(mappings)-1]
	assert.Equal(t, "snapshot", root["source_type"])
	assert.Equal(t, "scsi", root["disk_bus"])
	assert.Nil(t, root["tag"])
	assert.Nil(t, root["guest_format"])
}
