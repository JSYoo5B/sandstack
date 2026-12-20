package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L158-L197
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_actions.py#L195-L226
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L886-L934
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1849-L2019
func TestVolumeLegacyConnectionsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	action := owned + "/action"
	reserve := func() {
		f.send(t, http.MethodPost, action, `{"os-reserve":null}`, f.owner, http.StatusAccepted)
	}
	status := func() string {
		var detail struct {
			Volume struct {
				Status string `json:"status"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, owned, "", f.owner, http.StatusOK), &detail))
		return detail.Volume.Status
	}

	initialized := f.send(t, http.MethodPost, action,
		`{"os-initialize_connection":{"connector":{"host":"compute","enforce_multipath":true}}}`,
		f.owner, http.StatusOK)
	defaulted := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{"connector":{}}}`,
		f.owner, http.StatusOK)
	missing := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{}}`, f.owner, http.StatusBadRequest)
	nullConnector := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{"connector":null}}`,
		f.owner, http.StatusBadRequest)
	textConnector := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{"connector":"host"}}`,
		f.owner, http.StatusInternalServerError)
	readerInitialize := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{"connector":{}}}`,
		f.reader, http.StatusForbidden)
	readerTerminate := f.send(t, http.MethodPost, action, `{"os-terminate_connection":{"connector":null}}`,
		f.reader, http.StatusForbidden)
	reserve()
	attaching := status()
	f.send(t, http.MethodPost, action, `{"os-terminate_connection":{"connector":{"host":"compute"}}}`,
		f.owner, http.StatusAccepted)
	terminated := status()
	f.send(t, http.MethodPost, action, `{"os-terminate_connection":{"connector":"host"}}`, f.owner, http.StatusAccepted)
	f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/volumes/"+fixtureVolumeID+"/action", `{"os-reset_status":{"status":"maintenance"}}`,
		f.admin, http.StatusAccepted)
	maintenance := f.send(t, http.MethodPost, action, `{"os-initialize_connection":{"connector":{}}}`,
		f.owner, http.StatusBadRequest)

	assert.JSONEq(t, `{"connection_info":{"driver_volume_type":"sandstack","enforce_multipath":true,"data":{`+
		`"volume_id":"`+fixtureVolumeID+`","access_mode":"rw","qos_specs":null,"encrypted":false,`+
		`"cacheable":false,"enforce_multipath":true}}}`, string(initialized))
	assert.JSONEq(t, `{"connection_info":{"driver_volume_type":"sandstack","enforce_multipath":false,"data":{`+
		`"volume_id":"`+fixtureVolumeID+`","access_mode":"rw","qos_specs":null,"encrypted":false,`+
		`"cacheable":false,"enforce_multipath":false}}}`, string(defaulted))
	assert.Contains(t, string(missing), "'connector' is a required property")
	assert.Contains(t, string(nullConnector), "None is not of type 'object', 'string'")
	assert.Contains(t, string(textConnector), "computeFault")
	assertCinderPolicyRefusal(t, readerInitialize, "volume_extension:volume_actions:initialize_connection")
	assertCinderPolicyRefusal(t, readerTerminate, "volume_extension:volume_actions:terminate_connection")
	assert.Equal(t, "attaching", attaching)
	assert.Equal(t, "available", terminated)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: The volume connection cannot be `+
		`initialized in maintenance mode."}}`, string(maintenance))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L919-L934
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2591-L2664
func TestVolumeTerminateConnectionRefusesComputeAttachmentWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.0")
	status, _, body := request(t, instance, http.MethodPost,
		computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`,
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)

	err := volumes.TerminateConnection(t.Context(), client, fixtureVolumeID, volumes.TerminateConnectionOpts{}).ExtractErr()

	var conflict gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, http.StatusConflict, conflict.Actual)
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"ConflictNovaUsingAttachment: Detach volume `+
		`from instance `+fixtureServerID+` using the Compute API"}}`, string(conflict.Body))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L426-L502
func TestGophercloudInitializesAndTerminatesConnection(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.0")
	multipath := true
	require.NoError(t, volumes.Reserve(t.Context(), client, fixtureVolumeID).ExtractErr())

	info, err := volumes.InitializeConnection(t.Context(), client, fixtureVolumeID, volumes.InitializeConnectionOpts{
		Host: "compute", Initiator: "iqn.2026-12.test:compute", Multipath: &multipath,
	}).Extract()
	require.NoError(t, err)
	terminateErr := volumes.TerminateConnection(t.Context(), client, fixtureVolumeID, volumes.TerminateConnectionOpts{
		Host: "compute", Initiator: "iqn.2026-12.test:compute",
	}).ExtractErr()
	volume, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "sandstack", info["driver_volume_type"])
	assert.Equal(t, false, info["enforce_multipath"])
	require.IsType(t, map[string]any{}, info["data"])
	assert.Equal(t, fixtureVolumeID, info["data"].(map[string]any)["volume_id"])
	assert.NoError(t, terminateErr)
	assert.Equal(t, "available", volume.Status)
}
