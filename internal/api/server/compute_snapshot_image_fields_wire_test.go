package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unusedImageID = "0f0e0d0c-1111-4222-8333-444455556666"

func (s backupServer) snapshot(t *testing.T, metadata string) (int, []byte) {
	t.Helper()
	status, _, body := computeVersionCall(t, s.instance, s.member, "2.45", http.MethodPost,
		"/servers/"+s.id+"/action", `{"createImage":{"name":"snap","metadata":`+metadata+`}}`)
	return status, body
}

func novaFaultMessage(t *testing.T, body []byte, kind string) string {
	t.Helper()
	var faults map[string]struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(body, &faults), "%s", body)
	return faults[kind].Message
}

func acceptedImageID(t *testing.T, status int, body []byte) string {
	t.Helper()
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		ImageID string `json:"image_id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	return created.ImageID
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L480-L488
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/create_backup.py#L62
func TestNovaImageNamesLoseTheirTrailingNewlineWire(t *testing.T) {
	server := newBackupServer(t)
	for _, action := range []string{
		`{"createImage":{"name":"nightly\n"}}`,
		`{"createBackup":{"name":"nightly\n","backup_type":"daily","rotation":1}}`,
	} {
		status, _, body := computeVersionCall(t, server.instance, server.member, "2.45", http.MethodPost,
			"/servers/"+server.id+"/action", action)

		status, image := server.image(t, acceptedImageID(t, status, body))

		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, "nightly", image["name"], action)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L863-L891
func TestNovaSnapshotDropsEmptyKernelPropertiesWire(t *testing.T) {
	server := newBackupServer(t)

	status, body := server.snapshot(t, `{"kernel_id":" None ","ramdisk_id":"","purpose":""}`)
	_, dropped := server.image(t, acceptedImageID(t, status, body))
	status, body = server.snapshot(t, `{"kernel_id":"kernel","ramdisk_id":"ramdisk"}`)
	_, kept := server.image(t, acceptedImageID(t, status, body))

	assert.NotContains(t, dropped, "kernel_id")
	assert.NotContains(t, dropped, "ramdisk_id")
	assert.Equal(t, "", dropped["purpose"])
	assert.Equal(t, "kernel", kept["kernel_id"])
	assert.Equal(t, "ramdisk", kept["ramdisk_id"])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L863-L891
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1301-L1334
func TestNovaSnapshotMetadataNamedLikeImageFieldsWire(t *testing.T) {
	server := newBackupServer(t)
	server.control(t, "/hold-images")

	created := servers.CreateImage(t.Context(), server.clients.compute, server.id, servers.CreateImageOpts{
		Name: "snap",
		Metadata: map[string]string{
			"id": unusedImageID, "name": "other", "visibility": "public", "disk_format": "vmdk", "container_format": "ova",
			"os_hash_algo": "md5",
		},
	})
	imageID, err := created.ExtractImageID()
	require.NoError(t, err)
	_, queued := server.image(t, imageID)
	server.control(t, "/servers/"+server.id+"/complete-image")
	_, active := server.image(t, imageID)

	assert.Equal(t, unusedImageID, imageID)
	assert.Equal(t, "snap", queued["name"])
	assert.Equal(t, "private", queued["visibility"])
	assert.Equal(t, "vmdk", queued["disk_format"])
	assert.Equal(t, "ova", queued["container_format"])
	assert.Equal(t, "active", active["status"])
	assert.Equal(t, "qcow2", active["disk_format"])
	assert.Equal(t, "bare", active["container_format"])
	status, body := server.snapshot(t, `{"id":"`+unusedImageID+`"}`)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'glanceclient.exc.HTTPConflict'>")
}

// https://github.com/openstack/python-glanceclient/blob/616dbd4bba8b36100dae6e3307426376af814d2b/glanceclient/v2/images.py#L423-L436
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1557-L1638
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/domain/__init__.py#L42-L95
func TestNovaSnapshotRefusesReservedImageFieldsWire(t *testing.T) {
	server := newBackupServer(t)
	for _, test := range []struct {
		metadata, message string
		status            int
	}{
		{`{"min_ram":"64"}`, "<class 'TypeError'>", http.StatusInternalServerError},
		{`{"protected":"true"}`, "<class 'TypeError'>", http.StatusInternalServerError},
		{`{"size":"0"}`, "<class 'TypeError'>", http.StatusInternalServerError},
		{`{"disk_format":"floppy"}`, "<class 'TypeError'>", http.StatusInternalServerError},
		{`{"id":"short"}`, "<class 'TypeError'>", http.StatusInternalServerError},
		{`{"status":"active"}`, "Attribute 'status' is read-only.", http.StatusForbidden},
		{`{"checksum":"0"}`, "Attribute 'checksum' is read-only.", http.StatusForbidden},
		{`{"file":"x"}`, "Attribute 'file' is read-only.", http.StatusForbidden},
		{`{"deleted":"x"}`, "Attribute 'deleted' is reserved.", http.StatusForbidden},
		{`{"os_glance_x":"x"}`, "Attribute 'os_glance_x' is reserved.", http.StatusForbidden},
		{`{"owner":"other"}`, "You are not permitted to create images owned by 'other'", http.StatusForbidden},
	} {
		status, body := server.snapshot(t, test.metadata)

		kind := "forbidden"
		if test.status == http.StatusInternalServerError {
			kind = "computeFault"
		}
		assert.Equal(t, test.status, status, "%s: %s", test.metadata, body)
		assert.Contains(t, novaFaultMessage(t, body, kind), test.message, test.metadata)
	}

	server.act(t, `{"createBackup":{"name":"b","backup_type":"daily","rotation":1}}`)
	status, _, body := computeCall(t, server.instance, server.member, http.MethodPost, "/servers/"+server.id+"/action",
		`{"createBackup":{"name":"b","backup_type":"daily","rotation":1,"metadata":{"min_disk":"1"}}}`)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'TypeError'>")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L532-L543
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_members.py#L75-L79
func TestNovaSnapshotInstanceOwnerAddsAMemberWire(t *testing.T) {
	server := newBackupServer(t)

	status, body := server.snapshot(t, `{"instance_owner":""}`)
	_, image := server.image(t, acceptedImageID(t, status, body))
	assert.NotContains(t, image, "instance_owner")

	status, body = server.snapshot(t, `{"id":"`+unusedImageID+`","instance_owner":"project"}`)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, novaFaultMessage(t, body, "forbidden"), "Not allowed to create members for image "+unusedImageID+".")
	status, image = server.image(t, unusedImageID)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "queued", image["status"])
	status, _, body = computeCall(t, server.instance, server.member, http.MethodGet,
		"/servers/"+server.id+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status)
	var listed struct {
		Actions []json.RawMessage `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Len(t, listed.Actions, 2, "the refused snapshot records no action")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L631-L652
func TestNovaVolumeBackedSnapshotKeepsTheRawFormatWire(t *testing.T) {
	server := bootVolumeBackedServer(t)
	create := func(format string) (int, []byte) {
		status, _, body := computeVersionCall(t, server.instance, server.token, "2.45", http.MethodPost,
			"/servers/"+server.id+"/action", `{"createImage":{"name":"db","metadata":{"disk_format":"`+format+`"}}}`)
		return status, body
	}

	status, body := create("qcow2")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Unable to force activate with disk_format=qcow2"}}`,
		string(body))
	status, body = create("raw")
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}
