package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Cinder migrates an attached volume through Nova's swap, which finds neither a
// host nor a server that Nova did not attach the volume to.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2478
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L307-L311
func TestEncryptionRetypeNeedsNovaAttachmentsWire(t *testing.T) {
	for _, test := range []struct {
		name   string
		attach func(w completedOperationsWire, volumeID string)
		want   string
	}{
		{"server", func(w completedOperationsWire, volumeID string) {
			w.send(w.token, http.MethodPost, computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
				`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`, http.StatusOK)
		}, "sealed"},
		{"host", func(w completedOperationsWire, volumeID string) {
			w.send(w.admin, http.MethodPost, w.adminProject+"/volumes/"+volumeID+"/action",
				`{"os-attach":{"host_name":"storage-client","mountpoint":"/dev/vdb"}}`, http.StatusAccepted)
		}, "standard"},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newCompletedOperationsWire(t)
			created := w.send(w.admin, http.MethodPost, w.adminProject+"/types",
				`{"volume_type":{"name":"sealed"}}`, http.StatusOK)
			typeID := created["volume_type"].(map[string]any)["id"].(string)
			w.send(w.admin, http.MethodPost, w.adminProject+"/types/"+typeID+"/encryption",
				`{"encryption":{"provider":"plain","control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`,
				http.StatusOK)
			volumeID := w.create(`"size":1,"volume_type":"standard"`)
			test.attach(w, volumeID)
			attachmentID := func() any {
				return w.volume(volumeID)["attachments"].([]any)[0].(map[string]any)["attachment_id"]
			}
			before := attachmentID()

			w.post("/volumes/"+volumeID+"/action", `{"os-retype":{"new_type":"sealed","migration_policy":"on-demand"}}`)

			volume := w.volume(volumeID)
			assert.Equal(t, "in-use", volume["status"])
			assert.Equal(t, test.want, volume["volume_type"])
			assert.Equal(t, test.want == "sealed", before != attachmentID(), "a finished swap renews the attachment")
		})
	}
}
