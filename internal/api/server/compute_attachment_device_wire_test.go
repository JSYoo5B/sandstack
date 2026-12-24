package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/driver.py#L13569-L13589
func TestNovaIgnoresRequestedAttachmentDeviceWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	attach := func(volumeID, device string) (int, []byte) {
		status, _, body := computeVersionCall(t, instance, token, "2.96", http.MethodPost, attachments,
			`{"volumeAttachment":{"volumeId":"`+volumeID+`","device":`+device+`}}`)
		return status, body
	}
	spare := createDataVolume(t, instance, clients.volume, "refused")

	for _, refused := range []string{`"vdb"`, `"/dev/"`, `"/dev/1"`, `"/dev/VDB"`, `"/mnt/vdb"`, `""`} {
		status, body := attach(spare, refused)
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", refused, body)
		assert.Contains(t, string(body), "Invalid input for field/attribute device.", refused)
	}
	for _, accepted := range []struct{ requested, device string }{
		{`"/dev/vda"`, "/dev/vdb"},
		{`"/dev/vdb"`, "/dev/vdc"},
		{`"/dev/sdb"`, "/dev/vdd"},
		{`"/dev/xvdz"`, "/dev/vde"},
		{`"/dev/hdc3"`, "/dev/vdf"},
		{`"/dev/vd1"`, "/dev/vdg"},
		{`null`, "/dev/vdh"},
	} {
		status, body := attach(createDataVolume(t, instance, clients.volume, "data"), accepted.requested)
		require.Equal(t, http.StatusOK, status, "%s: %s", accepted.requested, body)
		assert.Contains(t, string(body), `"device":"`+accepted.device+`"`, accepted.requested)
	}
}
