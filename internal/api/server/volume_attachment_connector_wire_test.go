package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The lock around an update is named after the connector host.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2528-L2533
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/attachments.py#L243-L264
func TestAttachmentUpdateNeedsAConnectorHostWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	headers := map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.27"}
	collection := volumePath + "/" + f.project + "/attachments"
	var created struct {
		Attachment struct {
			ID string `json:"id"`
		} `json:"attachment"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, collection,
		`{"attachment":{"volume_uuid":"`+fixtureVolumeID+`"}}`, headers, http.StatusOK), &created))
	item := collection + "/" + created.Attachment.ID
	hostless := `{"attachment":{"connector":{"initiator":"iqn.example"}}}`

	refused := f.send(t, http.MethodPut, item, hostless, headers, http.StatusInternalServerError)
	shown := f.send(t, http.MethodGet, item, "", headers, http.StatusOK)
	f.send(t, http.MethodPut, collection+"/"+fixtureServerID, hostless, headers, http.StatusNotFound)
	f.send(t, http.MethodPut, item, `{"attachment":{"connector":{"host":null}}}`, headers, http.StatusOK)

	assert.JSONEq(t, faultBody("computeFault", 500, "Unable to update the attachment."), string(refused))
	assert.Contains(t, string(shown), `"status":"reserved"`)
}

func TestGophercloudAttachmentUpdateNeedsAConnectorHost(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	client.Microversion = "3.27"
	created, err := attachments.Create(t.Context(), client, attachments.CreateOpts{
		VolumeUUID: fixtureVolumeID, InstanceUUID: fixtureServerID,
	}).Extract()
	require.NoError(t, err)

	err = attachments.Update(t.Context(), client, created.ID, attachments.UpdateOpts{
		Connector: map[string]any{"initiator": "iqn.example"},
	}).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusInternalServerError))
}

// The storage protocol is not one that Cinder reports as cacheable, so the
// scheduler finds no backend for the extra spec.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2857-L2868
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/scheduler/filters/capabilities_filter.py#L53-L91
func TestCacheableVolumeTypeCannotBeScheduledWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project
	headers := map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.27"}

	for name, spec := range map[string]string{"cached": "<is> True", "other-text": "true"} {
		t.Run(name, func(t *testing.T) {
			f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types",
				`{"volume_type":{"name":"`+name+`","extra_specs":{"cacheable":"`+spec+`"}}}`, f.admin, http.StatusOK)
			var created struct {
				Volume struct {
					ID string `json:"id"`
				} `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/volumes",
				`{"volume":{"size":1,"volume_type":"`+name+`"}}`, f.owner, http.StatusAccepted), &created))
			volumeID := created.Volume.ID

			shown := f.send(t, http.MethodGet, base+"/volumes/"+volumeID, "", headers, http.StatusOK)
			messages := f.send(t, http.MethodGet, base+"/messages?resource_uuid="+volumeID, "", headers, http.StatusOK)

			assert.Contains(t, string(shown), `"status":"error"`)
			assert.Contains(t, string(messages), `"event_id":"VOLUME_VOLUME_001_003"`)
		})
	}
}
