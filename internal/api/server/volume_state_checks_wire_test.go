package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const retypeConflictBody = `{"badRequest":{"code":400,"message":"Invalid volume: Retype needs volume to be in ` +
	`available or in-use state, not be part of an active migration or a consistency group, requested type has ` +
	`to be different that the one from the volume, and for in-use volumes front-end qos specs cannot change."}}`

func createSizedType(t *testing.T, f volumePolicyWireFixture, body string) string {
	t.Helper()
	var created struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	data := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types", body, f.admin, http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &created))
	return created.VolumeType.ID
}

func createAdminVolume(t *testing.T, f volumePolicyWireFixture, body string) string {
	t.Helper()
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	base := volumePath + "/" + f.adminProject + "/volumes"
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base, body, f.admin, http.StatusAccepted), &created))
	return base + "/" + created.Volume.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L463-L497
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1958-L1982
func TestVolumeTypeSizeLimitsAndRetypeConflictsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	createSizedType(t, f, `{"volume_type":{"name":"bounded","extra_specs":`+
		`{"provisioning:min_vol_size":"2","provisioning:max_vol_size":"3"}}}`)
	const refused = "Invalid input received: Specified volume size of "
	const small = refused + "'1' is less than the minimum required size of '2' for volume type 'bounded'."
	const large = refused + "'4' is greater than the maximum allowable size of '3' for volume type 'bounded'."

	tooSmall := f.send(t, http.MethodPost, base+"/volumes",
		`{"volume":{"size":1,"volume_type":"bounded"}}`, f.admin, http.StatusBadRequest)
	bounded := createAdminVolume(t, f, `{"volume":{"size":2,"volume_type":"bounded"}}`)
	plain := createAdminVolume(t, f, `{"volume":{"size":1}}`)
	tooLarge := f.send(t, http.MethodPost, bounded+"/action", `{"os-extend":{"new_size":4}}`,
		f.admin, http.StatusBadRequest)
	retypeSmall := f.send(t, http.MethodPost, plain+"/action", `{"os-retype":{"new_type":"bounded"}}`,
		f.admin, http.StatusBadRequest)
	sameType := f.send(t, http.MethodPost, bounded+"/action", `{"os-retype":{"new_type":"bounded"}}`,
		f.admin, http.StatusBadRequest)
	f.send(t, http.MethodPost, bounded+"/action", `{"os-reset_status":{"status":"error"}}`,
		f.admin, http.StatusAccepted)
	wrongState := f.send(t, http.MethodPost, bounded+"/action", `{"os-retype":{"new_type":"standard"}}`,
		f.admin, http.StatusBadRequest)

	assert.Contains(t, string(tooSmall), small)
	assert.Contains(t, string(tooLarge), large)
	assert.Contains(t, string(retypeSmall), small)
	assert.JSONEq(t, retypeConflictBody, string(sameType))
	assert.JSONEq(t, retypeConflictBody, string(wrongState))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L268-L293
func TestVolumeTypeSizeLimitsFollowRequestedTypeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/volumes"
	createSizedType(t, f, `{"volume_type":{"name":"bounded","extra_specs":`+
		`{"provisioning:max_vol_size":"3"}}}`)
	source := createAdminVolume(t, f, `{"volume":{"size":2,"volume_type":"bounded"}}`)
	sourceID := source[strings.LastIndex(source, "/")+1:]
	f.send(t, http.MethodPost, source+"/action", `{"os-reset_status":{"status":"available"}}`,
		f.admin, http.StatusAccepted)

	f.send(t, http.MethodPost, base, `{"volume":{"size":4,"source_volid":"`+sourceID+`"}}`,
		f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, base,
		`{"volume":{"size":4,"volume_type":"bounded","source_volid":"`+sourceID+`"}}`,
		f.admin, http.StatusBadRequest)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3375-L3440
func TestInUseRetypeKeepsFrontEndQoSWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	fast := createSizedType(t, f, `{"volume_type":{"name":"fast"}}`)
	var specs struct {
		QoS struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base+"/qos-specs",
		`{"qos_specs":{"name":"limited","consumer":"front-end"}}`, f.admin, http.StatusOK), &specs))
	f.send(t, http.MethodGet, base+"/qos-specs/"+specs.QoS.ID+"/associate?vol_type_id="+fast, "",
		f.admin, http.StatusAccepted)
	volume := createAdminVolume(t, f, `{"volume":{"size":1}}`)
	f.send(t, http.MethodPost, volume+"/action", `{"os-reset_status":{"status":"available"}}`,
		f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, volume+"/action",
		`{"os-attach":{"instance_uuid":"`+fixtureVolumeID+`","mountpoint":"/dev/vdb"}}`,
		f.admin, http.StatusAccepted)

	refused := f.send(t, http.MethodPost, volume+"/action", `{"os-retype":{"new_type":"fast"}}`,
		f.admin, http.StatusBadRequest)

	assert.JSONEq(t, retypeConflictBody, string(refused))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L574-L596
func TestVolumeInMaintenanceRefusesUpdatesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := createAdminVolume(t, f, `{"volume":{"size":1}}`)
	f.send(t, http.MethodPost, volume+"/action", `{"os-reset_status":{"status":"available"}}`,
		f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, volume+"/action",
		`{"os-migrate_volume":{"host":"sandstack@sandstack#other","lock_volume":true}}`, f.admin, http.StatusAccepted)
	const maintenance = `{"badRequest":{"code":400,` +
		`"message":"Invalid volume: The volume cannot be updated during maintenance."}}`

	bootable := f.send(t, http.MethodPost, volume+"/action", `{"os-set_bootable":{"bootable":true}}`,
		f.admin, http.StatusBadRequest)
	renamed := f.send(t, http.MethodPut, volume, `{"volume":{"name":"new"}}`, f.admin, http.StatusBadRequest)

	assert.JSONEq(t, maintenance, string(bootable))
	assert.JSONEq(t, maintenance, string(renamed))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L799-L920
func TestLegacyAttachActionsOfBusyVolumesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := createAdminVolume(t, f, `{"volume":{"size":1}}`)
	action := volume + "/action"
	f.send(t, http.MethodPost, action, `{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, action,
		`{"os-migrate_volume":{"host":"sandstack@sandstack#other","lock_volume":true}}`, f.admin, http.StatusAccepted)

	attached := f.send(t, http.MethodPost, action,
		`{"os-attach":{"instance_uuid":"`+fixtureVolumeID+`","mountpoint":"/dev/vdb"}}`,
		f.admin, http.StatusBadRequest)
	detached := f.send(t, http.MethodPost, action, `{"os-detach":{}}`, f.admin, http.StatusBadRequest)
	f.send(t, http.MethodPost, action, `{"os-begin_detaching":{}}`, f.admin, http.StatusAccepted)

	assert.Contains(t, string(attached), "Invalid volume: The volume cannot be attached in maintenance mode.")
	assert.Contains(t, string(detached), "Invalid volume: The volume cannot be detached in maintenance mode.")
}
