package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L615-L675
func TestNovaReadsImageMetadataOfForeignVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	clients := newBootClients(t, f.instance)
	volumeID := createBootableVolume(t, f.instance, clients.volume)
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes/"+volumeID+"/action",
		`{"os-set_image_metadata":{"metadata":{"hw_disk_bus":"bogus"}}}`, f.owner, http.StatusOK)

	status, headers, body := computeVersionCall(t, f.instance, f.admin["X-Auth-Token"], "2.37", http.MethodPost,
		"/servers", `{"server":{"name":"guest","flavorRef":"1","networks":"none","block_device_mapping_v2":[`+
			`{"boot_index":0,"uuid":"`+volumeID+`","source_type":"volume","destination_type":"volume"}]}}`)

	require.NotEqual(t, f.project, f.adminProject)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid image metadata. Error: Field value bogus is invalid", status, headers, body)
}
