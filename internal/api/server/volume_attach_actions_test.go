package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const legacyInstanceID = "6f1d3f5c-8f47-4c4e-9c79-4f5c1f0d8a21"

func rollDetaching(t *testing.T, client *gophercloud.ServiceClient, volumeID string) error {
	t.Helper()
	body := map[string]any{"os-roll_detaching": map[string]any{}}
	_, err := client.Post(t.Context(), client.ServiceURL("volumes", volumeID, "action"), body, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
	return err
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L52-L156
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L754-L884
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1403-L1575
func TestGophercloudReservesAttachesAndDetachesVolume(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	created, err := volumes.Create(ctx, storage, volumes.CreateOpts{Name: "legacy attach", Size: 1}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	read := func() *volumes.Volume {
		t.Helper()
		volume, err := volumes.Get(ctx, storage, created.ID).Extract()
		require.NoError(t, err)
		return volume
	}

	require.NoError(t, volumes.Reserve(ctx, storage, created.ID).ExtractErr())
	reserved := read()
	require.NoError(t, volumes.Unreserve(ctx, storage, created.ID).ExtractErr())
	unreserved := read()
	require.NoError(t, volumes.Reserve(ctx, storage, created.ID).ExtractErr())
	require.NoError(t, volumes.Attach(ctx, storage, created.ID, volumes.AttachOpts{
		MountPoint: "/dev/vdc", InstanceUUID: legacyInstanceID, Mode: volumes.ReadWrite,
	}).ExtractErr())
	attached := read()
	require.NoError(t, volumes.BeginDetaching(ctx, storage, created.ID).ExtractErr())
	detaching := read()
	require.NoError(t, rollDetaching(t, storage, created.ID))
	rolledBack := read()
	require.NoError(t, volumes.BeginDetaching(ctx, storage, created.ID).ExtractErr())
	require.Len(t, attached.Attachments, 1)
	require.NoError(t, volumes.Detach(ctx, storage, created.ID, volumes.DetachOpts{
		AttachmentID: attached.Attachments[0].AttachmentID,
	}).ExtractErr())
	detached := read()

	assert.Equal(t, "attaching", reserved.Status)
	assert.Equal(t, "available", unreserved.Status)
	assert.Equal(t, "in-use", attached.Status)
	link := attached.Attachments[0]
	assert.Equal(t, created.ID, link.ID)
	assert.Equal(t, created.ID, link.VolumeID)
	assert.Equal(t, legacyInstanceID, link.ServerID)
	assert.Equal(t, "/dev/vdc", link.Device)
	assert.Empty(t, link.HostName)
	assert.NotEmpty(t, link.AttachmentID)
	assert.False(t, link.AttachedAt.IsZero())
	assert.Equal(t, map[string]string{"readonly": "False", "attached_mode": "rw"}, attached.Metadata)
	assert.Equal(t, "detaching", detaching.Status)
	assert.Equal(t, attached.Attachments, detaching.Attachments)
	assert.Equal(t, "in-use", rolledBack.Status)
	assert.Equal(t, "available", detached.Status)
	assert.Empty(t, detached.Attachments)
	assert.Equal(t, map[string]string{"readonly": "False"}, detached.Metadata)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L847-L854
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2591-L2664
func TestGophercloudLegacyAttachmentsStayOutOfCompute(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	listCompute := func() []volumeattach.VolumeAttachment {
		t.Helper()
		pages, err := volumeattach.List(compute, fixtureServerID).AllPages(ctx)
		require.NoError(t, err)
		result, err := volumeattach.ExtractVolumeAttachments(pages)
		require.NoError(t, err)
		return result
	}
	require.NoError(t, updateReadOnly(t, storage, fixtureVolumeID, true))

	rwErr := volumes.Attach(ctx, storage, fixtureVolumeID, volumes.AttachOpts{
		MountPoint: "/dev/vdb", InstanceUUID: fixtureServerID,
	}).ExtractErr()
	require.NoError(t, volumes.Attach(ctx, storage, fixtureVolumeID, volumes.AttachOpts{
		MountPoint: "/dev/vdb", InstanceUUID: fixtureServerID, Mode: volumes.ReadOnly,
	}).ExtractErr())
	legacy, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	computeView := listCompute()
	_, novaErr := volumeattach.Create(ctx, compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	novaDeleteErr := volumeattach.Delete(ctx, compute, fixtureServerID, fixtureVolumeID).ExtractErr()
	require.NoError(t, volumes.Detach(ctx, storage, fixtureVolumeID, volumes.DetachOpts{}).ExtractErr())
	require.NoError(t, updateReadOnly(t, storage, fixtureVolumeID, false))
	novaAttachment, err := volumeattach.Create(ctx, compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	require.NoError(t, err)
	cinderDetachErr := volumes.Detach(ctx, storage, fixtureVolumeID, volumes.DetachOpts{}).ExtractErr()
	reserveErr := volumes.Reserve(ctx, storage, fixtureVolumeID).ExtractErr()
	require.NoError(t, volumes.BeginDetaching(ctx, storage, fixtureVolumeID).ExtractErr())
	require.NoError(t, rollDetaching(t, storage, fixtureVolumeID))
	novaInUse, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.NoError(t, volumeattach.Delete(ctx, compute, fixtureServerID, fixtureVolumeID).ExtractErr())
	final, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(rwErr, http.StatusBadRequest), "%v", rwErr)
	assert.Equal(t, "in-use", legacy.Status)
	require.Len(t, legacy.Attachments, 1)
	assert.Equal(t, fixtureServerID, legacy.Attachments[0].ServerID)
	assert.Equal(t, "ro", legacy.Metadata["attached_mode"])
	assert.Empty(t, computeView)
	assert.True(t, gophercloud.ResponseCodeIs(novaErr, http.StatusBadRequest), "%v", novaErr)
	assert.True(t, gophercloud.ResponseCodeIs(novaDeleteErr, http.StatusNotFound), "%v", novaDeleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(cinderDetachErr, http.StatusConflict), "%v", cinderDetachErr)
	assert.True(t, gophercloud.ResponseCodeIs(reserveErr, http.StatusBadRequest), "%v", reserveErr)
	assert.Equal(t, "in-use", novaInUse.Status)
	require.Len(t, novaInUse.Attachments, 1)
	assert.Equal(t, novaAttachment.ServerID, novaInUse.Attachments[0].ServerID)
	assert.Equal(t, "available", final.Status)
	assert.Empty(t, final.Attachments)
	assert.Equal(t, map[string]string{"readonly": "False"}, final.Metadata)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_actions.py#L28-L105
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L146-L148
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/middleware/fault.py#L45-L79
func TestCinderAttachActionsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"}
	action := collection + "/" + fixtureVolumeID + "/action"
	fault := func(status int, kind, message string) string {
		data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}
	readVolume := func() wireVolume {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, collection+"/"+fixtureVolumeID, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var result struct {
			Volume wireVolume `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		return result.Volume
	}
	post := func(payload string) (int, []byte) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, action, payload, auth)
		return status, body
	}
	invalid := map[string]string{
		`{"os-attach":null}`: "Invalid input for field/attribute os-attach. Value: None. None is not of type 'object'",
		`{"os-attach":{"instance_uuid":"abc","mountpoint":"/dev/vdb"}}`: "Invalid input for field/attribute " +
			"instance_uuid. Value: abc. 'abc' is not a 'uuid'",
		`{"os-attach":{"instance_uuid":1,"mountpoint":"/dev/vdb"}}`: "Invalid input for field/attribute " +
			"instance_uuid. Value: 1. 1 is not of type 'string'",
		`{"os-attach":{"instance_uuid":null,"mountpoint":"/dev/vdb"}}`: "Invalid input for field/attribute " +
			"instance_uuid. Value: None. None is not of type 'string'",
		`{"os-attach":{"host_name":"h","mountpoint":""}}`: "Invalid input for field/attribute mountpoint. " +
			"Value: . '' should be non-empty",
		`{"os-attach":{"host_name":5,"mountpoint":"/dev/vdb"}}`: "Invalid input for field/attribute host_name. " +
			"Value: 5. 5 is not of type 'string'",
		`{"os-attach":{"host_name":"h","mountpoint":"/dev/vdb","mode":"wo"}}`: "Invalid input for field/attribute " +
			"mode. Value: wo. 'wo' is not one of ['rw', 'ro']",
		`{"os-attach":{"host_name":"h"}}`: "Invalid input for field/attribute os-attach. " +
			"Value: {'host_name': 'h'}. 'mountpoint' is a required property",
		`{"os-attach":{"mountpoint":"/dev/vdb"}}`: "Invalid input for field/attribute os-attach. " +
			"Value: {'mountpoint': '/dev/vdb'}. {'mountpoint': '/dev/vdb'} is not valid under any of the given schemas",
		`{"os-attach":{"host_name":"h","mountpoint":"/dev/vdb","zone":1}}`: "Invalid input for field/attribute " +
			"os-attach. Value: {'host_name': 'h', 'mountpoint': '/dev/vdb', 'zone': 1}. " +
			"Additional properties are not allowed ('zone' was unexpected)",
		`{"os-detach":[]}`: "Invalid input for field/attribute os-detach. Value: []. " +
			"[] is not of type 'object', 'null'",
		`{"os-detach":{"attachment_id":"abc"}}`: "Invalid input for field/attribute attachment_id. Value: abc. " +
			"'abc' is not valid under any of the given schemas",
		`{"os-detach":{"attachment":"x"}}`: "Invalid input for field/attribute os-detach. " +
			"Value: {'attachment': 'x'}. Additional properties are not allowed ('attachment' was unexpected)",
	}

	for payload, message := range invalid {
		status, body := post(payload)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", payload, body)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", message), string(body), payload)
	}
	assert.Equal(t, "available", readVolume().Status)

	for _, payload := range []string{`{"os-begin_detaching":null}`, `{"os-reserve":{}}`, `{"os-attach":{` +
		`"host_name":"h","mountpoint":"/dev/vdb"}}`} {
		missing := "00000000-0000-0000-0000-000000000000"
		status, _, body := request(t, instance, http.MethodPost, collection+"/"+missing+"/action", payload, auth)
		foreignStatus, _, foreignBody := request(t, instance, http.MethodPost,
			volumePath+"/"+volumeProjectID(t, second)+"/volumes/"+fixtureVolumeID+"/action", payload,
			map[string]string{"X-Auth-Token": second.Token()})

		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found."), string(body))
		assert.Equal(t, http.StatusNotFound, foreignStatus, "%s", foreignBody)
	}

	beginStatus, beginBody := post(`{"os-begin_detaching":{}}`)
	unreserveStatus, unreserveBody := post(`{"os-unreserve":null}`)
	rollStatus, rollBody := post(`{"os-roll_detaching":{}}`)
	unknownStatus, unknownBody := post(`{"os-detach":{"attachment_id":"` + legacyInstanceID + `"}}`)
	untouched := readVolume()
	readOnlyStatus, readOnlyBody := post(`{"os-update_readonly_flag":{"readonly":true}}`)
	rwStatus, rwBody := post(`{"os-attach":{"host_name":"Edge_Host","mountpoint":"/dev/vdb"}}`)
	roStatus, roBody := post(`{"os-attach":{"host_name":"Edge_Host","mountpoint":"/dev/vdb","mode":"ro"}}`)
	attached := readVolume()
	reserveStatus, reserveBody := post(`{"os-reserve":null}`)
	secondStatus, secondBody := post(`{"os-attach":{"instance_uuid":"` + legacyInstanceID + `","mountpoint":"/dev/vdc"` +
		`,"mode":"ro"}}`)
	detachStatus, detachBody := post(`{"os-detach":null}`)
	detached := readVolume()

	assert.Equal(t, http.StatusBadRequest, beginStatus, "%s", beginBody)
	assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", "Invalid volume: Unable to detach volume. "+
		"Volume status must be 'in-use' and attach_status must be 'attached' to detach."), string(beginBody))
	assert.Equal(t, http.StatusAccepted, unreserveStatus, "%s", unreserveBody)
	assert.Equal(t, http.StatusAccepted, rollStatus, "%s", rollBody)
	assert.Equal(t, http.StatusConflict, unknownStatus, "%s", unknownBody)
	assert.JSONEq(t, fault(http.StatusConflict, "conflictingRequest",
		"ConflictNovaUsingAttachment: Detach volume from instance  using the Compute API"), string(unknownBody))
	assert.Equal(t, "available", untouched.Status)
	require.Equal(t, http.StatusAccepted, readOnlyStatus, "%s", readOnlyBody)
	assert.Equal(t, http.StatusBadRequest, rwStatus, "%s", rwBody)
	assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
		"Invalid attaching mode 'rw' for volume "+fixtureVolumeID+"."), string(rwBody))
	assert.Equal(t, http.StatusAccepted, roStatus, "%s", roBody)
	assert.Empty(t, roBody)
	assert.Equal(t, "in-use", attached.Status)
	assert.Equal(t, map[string]string{"readonly": "True", "attached_mode": "ro"}, attached.Metadata)
	var links []map[string]any
	require.NoError(t, json.Unmarshal(attached.Attachments, &links))
	require.Len(t, links, 1)
	assert.Nil(t, links[0]["server_id"])
	assert.Nil(t, links[0]["host_name"])
	assert.Equal(t, "/dev/vdb", links[0]["device"])
	assert.Equal(t, http.StatusBadRequest, reserveStatus, "%s", reserveBody)
	assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
		"Invalid volume: Volume status must be available to reserve, but the status is in-use."), string(reserveBody))
	assert.Equal(t, http.StatusBadRequest, secondStatus, "%s", secondBody)
	assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
		"Invalid volume: volume is already attached and multiple attachments are not enabled"), string(secondBody))
	assert.Equal(t, http.StatusAccepted, detachStatus, "%s", detachBody)
	assert.Equal(t, "available", detached.Status)
	assert.JSONEq(t, `[]`, string(detached.Attachments))
	assert.Equal(t, map[string]string{"readonly": "True"}, detached.Metadata)
}
