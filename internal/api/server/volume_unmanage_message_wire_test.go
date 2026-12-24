package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The message belongs to the administrator's project, so the volume's owner
// does not see it.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L465-L474
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/message/api.py#L60-L110
func TestEncryptedUnmanageMessageBelongsToTheRequesterWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminBase := volumePath + "/" + f.adminProject
	ownerBase := volumePath + "/" + f.project
	typeID := createWireVolumeType(t, f, `{"volume_type":{"name":"locked"}}`)
	f.send(t, http.MethodPost, adminBase+"/types/"+typeID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`,
		f.admin, http.StatusOK)
	volumeID := createdResourceID(t, "volume", f.send(t, http.MethodPost, ownerBase+"/volumes",
		`{"volume":{"size":1,"volume_type":"locked"}}`, f.owner, http.StatusAccepted))
	messages := func(base string, headers map[string]string) []wireUserMessage {
		t.Helper()
		var listed struct {
			Messages []wireUserMessage `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, base+"/messages", "", map[string]string{
			"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3",
		}, http.StatusOK), &listed))
		return listed.Messages
	}

	f.send(t, http.MethodPost, adminBase+"/volumes/"+volumeID+"/action", `{"os-unmanage":{}}`,
		f.admin, http.StatusBadRequest)

	recorded := messages(adminBase, f.admin)
	require.Len(t, recorded, 1)
	assert.Equal(t, volumeID, recorded[0].ResourceUUID)
	assert.Equal(t, "VOLUME_VOLUME_006_008", recorded[0].EventID)
	assert.Empty(t, messages(ownerBase, f.owner))
}
