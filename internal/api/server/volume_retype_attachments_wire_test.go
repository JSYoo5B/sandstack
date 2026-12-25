package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Cinder migrates an attached volume through Nova's swap, which finds neither a
// host nor a server that Nova did not attach the volume to, and refuses a
// stopped server. The migration status keeps the outcome.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2478
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L307-L311
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5507-L5510
func TestEncryptionRetypeNeedsNovaAttachmentsWire(t *testing.T) {
	attachToServer := func(w completedOperationsWire, volumeID string) {
		w.send(w.token, http.MethodPost, computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
			`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`, http.StatusOK)
	}
	for _, test := range []struct {
		name      string
		attach    func(w completedOperationsWire, volumeID string)
		status    string
		want      string
		migration string
	}{
		{"nothing", func(completedOperationsWire, string) {}, "available", "sealed", "success"},
		{"server", attachToServer, "in-use", "sealed", "success"},
		{"stopped server", func(w completedOperationsWire, volumeID string) {
			attachToServer(w, volumeID)
			w.send(w.token, http.MethodPost, computePath+"/servers/"+fixtureServerID+"/action",
				`{"os-stop":null}`, http.StatusAccepted)
		}, "in-use", "standard", "error"},
		{"host", func(w completedOperationsWire, volumeID string) {
			w.send(w.admin, http.MethodPost, w.adminProject+"/volumes/"+volumeID+"/action",
				`{"os-attach":{"host_name":"storage-client","mountpoint":"/dev/vdb"}}`, http.StatusAccepted)
		}, "in-use", "standard", "error"},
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
			attachmentIDs := func() []any {
				var ids []any
				for _, attachment := range w.volume(volumeID)["attachments"].([]any) {
					ids = append(ids, attachment.(map[string]any)["attachment_id"])
				}
				return ids
			}
			before := attachmentIDs()

			w.post("/volumes/"+volumeID+"/action", `{"os-retype":{"new_type":"sealed","migration_policy":"on-demand"}}`)

			volume := w.send(w.admin, http.MethodGet, w.adminProject+"/volumes/"+volumeID, "",
				http.StatusOK)["volume"].(map[string]any)
			assert.Equal(t, test.status, volume["status"])
			assert.Equal(t, test.want, volume["volume_type"])
			assert.Equal(t, test.migration, volume["migration_status"])
			renewed := !assert.ObjectsAreEqual(before, attachmentIDs())
			assert.Equal(t, test.name == "server", renewed, "a finished swap renews the attachment")
		})
	}
}

// Nova records the swap that an accepted migration asks for, and nothing for a
// retype that never migrates.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3179-L3213
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5507-L5581
func TestEncryptionRetypeRecordsTheServerSwapWire(t *testing.T) {
	for _, test := range []struct {
		name     string
		provider string
		policy   string
		want     []any
	}{
		{"swapped", "plain", "on-demand", []any{"swap_volume"}},
		{"refused by libvirt", "luks", "on-demand", []any{"swap_volume"}},
		{"no migration", "plain", "never", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newCompletedOperationsWire(t)
			created := w.send(w.admin, http.MethodPost, w.adminProject+"/types",
				`{"volume_type":{"name":"sealed"}}`, http.StatusOK)
			typeID := created["volume_type"].(map[string]any)["id"].(string)
			w.send(w.admin, http.MethodPost, w.adminProject+"/types/"+typeID+"/encryption",
				`{"encryption":{"provider":"`+test.provider+`","control_location":"front-end","cipher":"aes-xts-plain64"}}`,
				http.StatusOK)
			volumeID := w.create(`"size":1,"volume_type":"standard"`)
			server := computePath + "/servers/" + fixtureServerID
			w.send(w.token, http.MethodPost, server+"/os-volume_attachments",
				`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`, http.StatusOK)

			w.post("/volumes/"+volumeID+"/action",
				`{"os-retype":{"new_type":"sealed","migration_policy":"`+test.policy+`"}}`)

			var swaps []any
			actions := w.send(w.token, http.MethodGet, server+"/os-instance-actions", "", http.StatusOK)
			for _, action := range actions["instanceActions"].([]any) {
				if name := action.(map[string]any)["action"]; name == "swap_volume" {
					swaps = append(swaps, name)
				}
			}
			assert.Equal(t, test.want, swaps)
			volume := w.volume(volumeID)
			assert.Equal(t, "in-use", volume["status"])
			assert.Equal(t, test.name == "swapped", volume["volume_type"] == "sealed")
		})
	}
}
