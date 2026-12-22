package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type volumeUserMessage struct {
	ID           string `json:"id"`
	EventID      string `json:"event_id"`
	UserMessage  string `json:"user_message"`
	MessageLevel string `json:"message_level"`
	RequestID    string `json:"request_id"`
	ResourceType string `json:"resource_type"`
	ResourceUUID string `json:"resource_uuid"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/flows/create_volume.py#L141-L162
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/messages.py
func TestGophercloudVolumeOfUnmetTypeEndsInErrorWithMessage(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
		Name: "elsewhere", ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)

	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1, VolumeType: "elsewhere"}, nil).Extract()
	require.NoError(t, err)
	shown, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	headers := map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.48",
	}
	base := volumePath + "/" + f.adminProject
	var detail struct {
		Volume map[string]any `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, base+"/volumes/"+created.ID, "", headers, http.StatusOK), &detail))
	var listed struct {
		Messages []volumeUserMessage `json:"messages"`
		Links    []map[string]string `json:"messages_links"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet,
		base+"/messages?resource_uuid="+created.ID+"&limit=1", "", headers, http.StatusOK), &listed))
	require.Len(t, listed.Messages, 1)
	message := listed.Messages[0]

	assert.Equal(t, "creating", created.Status)
	assert.Equal(t, "error", shown.Status)
	assert.Contains(t, detail.Volume, "os-vol-host-attr:host")
	assert.Nil(t, detail.Volume["os-vol-host-attr:host"])
	assert.Nil(t, detail.Volume["service_uuid"])
	assert.Equal(t, "VOLUME_VOLUME_001_003", message.EventID)
	assert.Equal(t, "schedule allocate volume:Could not find any available weighted backend.", message.UserMessage)
	assert.Equal(t, "ERROR", message.MessageLevel)
	assert.Equal(t, "VOLUME", message.ResourceType)
	assert.Equal(t, created.ID, message.ResourceUUID)
	assert.NotEmpty(t, message.RequestID)
	assert.Len(t, listed.Links, 1)

	path := base + "/messages/" + message.ID
	f.send(t, http.MethodGet, volumePath+"/"+f.project+"/messages/"+message.ID, "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3"},
		http.StatusNotFound)
	f.send(t, http.MethodGet, path, "", headers, http.StatusOK)
	f.send(t, http.MethodDelete, path, "", headers, http.StatusNoContent)
	f.send(t, http.MethodGet, path, "", headers, http.StatusNotFound)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L322-L374
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filter_scheduler.py#L151-L171
func TestGophercloudRetypeToUnmetTypeKeepsTheCurrentType(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
		Name: "elsewhere", ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)
	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+created.ID+"/complete-create")

	require.NoError(t, volumes.ChangeType(ctx, client, created.ID,
		volumes.ChangeTypeOpts{NewType: "elsewhere"}).ExtractErr())
	shown, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "standard", shown.VolumeType)
	assert.Equal(t, "available", shown.Status)
	assert.JSONEq(t, `{"messages":[]}`, string(f.send(t, http.MethodGet,
		volumePath+"/"+f.adminProject+"/messages", "",
		map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3"},
		http.StatusOK)))
}
