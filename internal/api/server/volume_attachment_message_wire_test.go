package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An unparsable per-GB QoS value fails the connection after the reservation.
// The message belongs to the project of the request, not of the volume.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4983-L4997
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/message/message_field.py#L39
func TestFailedAttachmentConnectionLeavesUserMessageWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.27"}
	admin := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.27"}
	base := volumePath + "/" + f.project
	adminBase := volumePath + "/" + f.adminProject
	var spec struct {
		QoSSpecs struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, adminBase+"/qos-specs",
		`{"qos_specs":{"name":"gold","consumer":"front-end","total_iops_sec_per_gb":"5.0"}}`,
		f.admin, http.StatusOK), &spec))
	f.send(t, http.MethodGet, adminBase+"/qos-specs/"+spec.QoSSpecs.ID+"/associate?vol_type_id="+standardVolumeTypeID,
		"", f.admin, http.StatusAccepted)
	type attachmentList struct {
		Attachments []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"attachments"`
	}
	type messageList struct {
		Messages []wireUserMessage `json:"messages"`
	}
	ownerMessages := func() []wireUserMessage {
		t.Helper()
		var listed messageList
		require.NoError(t, json.Unmarshal(
			f.send(t, http.MethodGet, base+"/messages?sort=created_at:asc", "", owner, http.StatusOK), &listed))
		return listed.Messages
	}
	want := func(headers http.Header) wireUserMessage {
		return wireUserMessage{
			RequestID: headers.Get("X-Openstack-Request-Id"), ResourceType: "VOLUME", ResourceUUID: fixtureVolumeID,
			EventID: "VOLUME_VOLUME_004_001", UserMessage: "update attachment:An unknown error occurred.",
		}
	}
	connector := `"connector":{"host":"compute-1"}`

	status, createHeaders, data := request(t, f.instance, http.MethodPost, base+"/attachments",
		`{"attachment":{"volume_uuid":"`+fixtureVolumeID+`",`+connector+`}}`, owner)
	require.Equal(t, http.StatusInternalServerError, status, "%s", data)
	var stored attachmentList
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, base+"/attachments", "", owner, http.StatusOK), &stored))
	require.Len(t, stored.Attachments, 1)
	afterCreate := ownerMessages()
	item := "/attachments/" + stored.Attachments[0].ID
	update := `{"attachment":{` + connector + `}}`
	status, updateHeaders, data := request(t, f.instance, http.MethodPut, base+item, update, owner)
	require.Equal(t, http.StatusInternalServerError, status, "%s", data)
	afterUpdate := ownerMessages()
	status, adminHeaders, data := request(t, f.instance, http.MethodPut, adminBase+item, update, admin)
	require.Equal(t, http.StatusInternalServerError, status, "%s", data)
	afterAdminUpdate := ownerMessages()
	var all messageList
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, adminBase+"/messages", "", admin, http.StatusOK), &all))

	assert.Equal(t, "error_attaching", stored.Attachments[0].Status)
	assert.Equal(t, []wireUserMessage{want(createHeaders)}, afterCreate)
	assert.ElementsMatch(t, []wireUserMessage{want(createHeaders), want(updateHeaders)}, afterUpdate)
	assert.ElementsMatch(t, afterUpdate, afterAdminUpdate)
	assert.Contains(t, all.Messages, want(adminHeaders))
}
