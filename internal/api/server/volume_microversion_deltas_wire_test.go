package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const emulatedVolumeServiceUUID = "5a9d4c3e-7b1f-4e2a-9c6d-3f8b2e1a0d47"

func (w createSourcesWire) availableVolume() string {
	w.t.Helper()
	id := w.createdID("3.0", `{"volume":{"size":1}}`)
	w.control(volumeCompleteCreatePath(id))
	return id
}

func (w createSourcesWire) sendAt(method, path, body, version string) (int, map[string]any, []byte) {
	w.t.Helper()
	status, headers, data := w.send(method, path, body, w.auth(version))
	assert.Equal(w.t, "volume "+version, headers.Get("OpenStack-API-Version"))
	var decoded map[string]any
	if len(data) > 0 && status < http.StatusBadRequest {
		require.NoError(w.t, json.Unmarshal(data, &decoded))
	}
	return status, decoded, data
}

func withVersion(headers map[string]string, version string) map[string]string {
	versioned := maps.Clone(headers)
	versioned["OpenStack-API-Version"] = "volume " + version
	return versioned
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L195-L207
func TestVolumeServiceFieldsByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	volume := project + "/volumes/" + fixtureVolumeID

	for _, test := range []struct {
		name, method, path, body, version, key string
		present                                bool
	}{
		{"show before 3.48", http.MethodGet, volume, "", "3.47", "volume", false},
		{"show at 3.48", http.MethodGet, volume, "", "3.48", "volume", true},
		{"show at latest", http.MethodGet, volume, "", "3.66", "volume", true},
		{"show at 3.69", http.MethodGet, volume, "", "3.69", "volume", true},
		{"detail list at 3.70", http.MethodGet, project + "/volumes/detail", "", "3.70", "volumes", true},
		{"update at 3.48", http.MethodPut, volume, `{"volume":{"name":"renamed"}}`, "3.48", "volume", true},
		{"create at 3.48", http.MethodPost, project + "/volumes", `{"volume":{"size":1}}`, "3.48", "volume", true},
		{"detail list at 3.48", http.MethodGet, project + "/volumes/detail", "", "3.48", "volumes", true},
		{"summary list at 3.48", http.MethodGet, project + "/volumes", "", "3.48", "volumes", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, decoded, data := wire.sendAt(test.method, test.path, test.body, test.version)

			require.Less(t, status, http.StatusBadRequest, "%s", data)
			views := []any{decoded[test.key]}
			if list, ok := decoded[test.key].([]any); ok {
				views = list
			}
			require.NotEmpty(t, views)
			for _, view := range views {
				fields := view.(map[string]any)
				if !test.present {
					assert.NotContains(t, fields, "shared_targets")
					assert.NotContains(t, fields, "service_uuid")
					continue
				}
				assert.Equal(t, false, fields["shared_targets"])
				assert.Equal(t, emulatedVolumeServiceUUID, fields["service_uuid"])
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/backups.py#L54-L56
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L147-L202
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L637-L661
func TestBackupAvailabilityZoneByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)

	for _, test := range []struct {
		name, version, zone string
		status              int
		backupStatus        string
		backupZone          string
		failReason          any
		volumeStatus        string
	}{
		{"zone before 3.51", "3.50", `"nova"`, http.StatusBadRequest, "", "", nil, "available"},
		{"standard zone", "3.51", `"nova"`, http.StatusAccepted, "creating", "nova", nil, "backing-up"},
		{"null zone", "3.51", `null`, http.StatusAccepted, "creating", "nova", nil, "backing-up"},
		{"zone without a backup service", "3.51", `"elsewhere"`, http.StatusAccepted, "error", "elsewhere",
			"Service not found for creating backup.", "available"},
	} {
		t.Run(test.name, func(t *testing.T) {
			volumeID := wire.availableVolume()
			body := `{"backup":{"volume_id":"` + volumeID + `","availability_zone":` + test.zone + `}}`

			status, created, data := wire.sendAt(http.MethodPost, project+"/backups", body, test.version)

			require.Equal(t, test.status, status, "%s", data)
			assert.Equal(t, test.volumeStatus, wire.read(project + "/volumes/" + volumeID)["status"])
			if test.status != http.StatusAccepted {
				return
			}
			backupID := created["backup"].(map[string]any)["id"].(string)
			backup := wire.read(project + "/backups/" + backupID)
			assert.Equal(t, test.backupStatus, backup["status"])
			assert.Equal(t, test.backupZone, backup["availability_zone"])
			assert.Equal(t, test.failReason, backup["fail_reason"])
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L76-L123
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L501
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/type_extra_specs.py#L21-L25
func TestVolumeTypeExtraSpecsFilterByMicroversionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	createWireVolumeType(t, f, `{"volume_type":{"name":"zoned","extra_specs":{"RESKEY:availability_zones":"nova"}}}`)
	createWireVolumeType(t, f, `{"volume_type":{"name":"backend","extra_specs":{"volume_backend_name":"lvm"}}}`)
	types := volumePath + "/" + f.project + "/types?"
	zoned := url.Values{"extra_specs": {`{"RESKEY:availability_zones":"nova"}`}}.Encode()
	backend := url.Values{"extra_specs": {`{"volume_backend_name":"lvm"}`}}.Encode()

	for _, test := range []struct {
		name, version, query string
		status               int
		names                []string
		fault                string
	}{
		{"extra_specs ignored before 3.52", "3.51", zoned, http.StatusOK,
			[]string{"__DEFAULT__", "standard", "backend", "zoned"}, ""},
		{"unknown filter ignored before 3.52", "3.51", "name=zoned", http.StatusOK,
			[]string{"__DEFAULT__", "standard", "backend", "zoned"}, ""},
		{"user visible extra spec", "3.52", zoned, http.StatusOK, []string{"zoned"}, ""},
		{"sensitive extra spec", "3.52", backend, http.StatusOK, []string{}, ""},
		{"all_tenants ignored", "3.52", "all_tenants=1&" + zoned, http.StatusOK, []string{"zoned"}, ""},
		{"unknown filter", "3.52", "name=zoned", http.StatusBadRequest, nil,
			"Invalid filters name are found in query options."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, data := request(t, f.instance, http.MethodGet, types+test.query, "",
				withVersion(f.owner, test.version))

			require.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				assert.JSONEq(t, cinderBadRequest(test.fault), string(data))
				return
			}
			var listed struct {
				VolumeTypes []struct {
					Name string `json:"name"`
				} `json:"volume_types"`
			}
			require.NoError(t, json.Unmarshal(data, &listed))
			names := []string{}
			for _, volumeType := range listed.VolumeTypes {
				names = append(names, volumeType.Name)
			}
			assert.ElementsMatch(t, test.names, names)
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L83-L84
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L117-L123
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L350-L359
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L478-L481
func TestVolumeStrictSchemaByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	volume := project + "/volumes/" + fixtureVolumeID

	for _, test := range []struct {
		name, method, path, body, version string
		status                            int
		fault                             string
	}{
		{"create ignores unknown fields before 3.53", http.MethodPost, project + "/volumes",
			`{"volume":{"size":1,"user_id":"someone"}}`, "3.52", http.StatusAccepted, ""},
		{"create rejects unknown fields", http.MethodPost, project + "/volumes",
			`{"volume":{"size":1,"user_id":"someone"}}`, "3.53", http.StatusBadRequest,
			"Invalid input for field/attribute volume. Value: {'size': 1, 'user_id': 'someone'}. " +
				"Additional properties are not allowed ('user_id' was unexpected)"},
		{"create with documented fields", http.MethodPost, project + "/volumes",
			`{"volume":{"size":1,"name":"strict"}}`, "3.53", http.StatusAccepted, ""},
		{"empty update before 3.53", http.MethodPut, volume, `{"volume":{}}`, "3.52", http.StatusOK, ""},
		{"empty update", http.MethodPut, volume, `{"volume":{}}`, "3.53", http.StatusBadRequest,
			"Invalid input for field/attribute volume. Value: {}. {} is not valid under any of the given schemas"},
		{"update with a field", http.MethodPut, volume, `{"volume":{"description":"kept"}}`, "3.53",
			http.StatusOK, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, data := wire.sendAt(test.method, test.path, test.body, test.version)

			assert.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				assert.JSONEq(t, cinderBadRequest(test.fault), string(data))
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/attachments.py#L61-L63
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/attachments.py#L108-L211
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2509-L2523
func TestAttachmentModeByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	const server = "4a3b2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c1d"

	for _, test := range []struct {
		name, version, mode string
		status              int
		attachMode          string
		fault               string
	}{
		{"mode before 3.54", "3.53", `,"mode":"ro"`, http.StatusBadRequest, "",
			"Invalid input for field/attribute attachment. Value: {'instance_uuid': '" + server +
				"', 'mode': 'ro', 'volume_uuid': '%s'}. Additional properties are not allowed ('mode' was unexpected)"},
		{"no mode", "3.54", "", http.StatusOK, "null", ""},
		{"read-only", "3.54", `,"mode":"ro"`, http.StatusOK, "ro", ""},
		{"read-write", "3.54", `,"mode":"rw"`, http.StatusOK, "rw", ""},
		{"unknown mode", "3.54", `,"mode":"wo"`, http.StatusBadRequest, "",
			"Invalid input for field/attribute mode. Value: wo. 'wo' is not one of ['rw', 'ro']"},
	} {
		t.Run(test.name, func(t *testing.T) {
			volumeID := wire.availableVolume()
			body := `{"attachment":{"instance_uuid":"` + server + `"` + test.mode + `,"volume_uuid":"` + volumeID + `"}}`

			status, created, data := wire.sendAt(http.MethodPost, project+"/attachments", body, test.version)

			require.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				fault := test.fault
				if test.version == "3.53" {
					fault = fmt.Sprintf(test.fault, volumeID)
				}
				assert.JSONEq(t, cinderBadRequest(fault), string(data))
				return
			}
			assert.Equal(t, test.attachMode, created["attachment"].(map[string]any)["attach_mode"])
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_transfer.py#L61-L79
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/transfers.py#L52-L100
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L131-L197
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L81-L113
func TestTransferSnapshotsAndHistoryByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	projectID := project[len(volumePath)+1:]

	for _, test := range []struct {
		name, version, field string
		status               int
		fault                string
		fields               map[string]any
	}{
		{"no_snapshots before 3.55", "3.54", `,"no_snapshots":true`, http.StatusBadRequest,
			"Invalid input for field/attribute transfer. Value: {'volume_id': '%s', 'no_snapshots': True}. " +
				"Additional properties are not allowed ('no_snapshots' was unexpected)", nil},
		{"pending snapshot without no_snapshots", "3.55", "", http.StatusBadRequest,
			"Invalid snapshot: snapshot: %s status must be available", nil},
		{"pending snapshot left behind", "3.55", `,"no_snapshots":true`, http.StatusAccepted, "",
			map[string]any{"no_snapshots": true}},
		{"history fields", "3.57", `,"no_snapshots":"yes"`, http.StatusAccepted, "", map[string]any{
			"no_snapshots": true, "source_project_id": projectID, "destination_project_id": nil, "accepted": false,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			volumeID := wire.availableVolume()
			status, snapshot, data := wire.sendAt(http.MethodPost, project+"/snapshots",
				`{"snapshot":{"volume_id":"`+volumeID+`"}}`, "3.0")
			require.Equal(t, http.StatusAccepted, status, "%s", data)
			snapshotID := snapshot["snapshot"].(map[string]any)["id"].(string)
			body := `{"transfer":{"volume_id":"` + volumeID + `"` + test.field + `}}`

			status, created, data := wire.sendAt(http.MethodPost, project+"/volume-transfers", body, test.version)

			require.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				fault := fmt.Sprintf(test.fault, snapshotID)
				if test.version == "3.54" {
					fault = fmt.Sprintf(test.fault, volumeID)
				}
				assert.JSONEq(t, cinderBadRequest(fault), string(data))
				return
			}
			transfer := created["transfer"].(map[string]any)
			_, shown, data := wire.sendAt(http.MethodGet,
				project+"/volume-transfers/"+transfer["id"].(string), "", test.version)
			require.NotNil(t, shown, "%s", data)
			_, legacy, data := wire.sendAt(http.MethodGet,
				project+"/volume-transfers/"+transfer["id"].(string), "", "3.54")
			require.NotNil(t, legacy, "%s", data)
			for key, value := range test.fields {
				assert.Equal(t, value, transfer[key], key)
				assert.Equal(t, value, shown["transfer"].(map[string]any)[key], key)
				assert.NotContains(t, legacy["transfer"], key)
			}
			if test.version == "3.55" {
				assert.NotContains(t, transfer, "accepted")
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/backups.py#L63-L107
func TestBackupUserIDByMicroversionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	var volume struct {
		Volume struct {
			UserID string `json:"user_id"`
		} `json:"volume"`
	}
	created := f.send(t, http.MethodPost, projectPath+"/volumes", `{"volume":{"size":1}}`, f.owner, http.StatusAccepted)
	require.NoError(t, json.Unmarshal(created, &volume))
	f.send(t, http.MethodPost, projectPath+"/backups",
		fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)

	for _, test := range []struct {
		name, version string
		headers       map[string]string
		path          string
		userID        any
	}{
		{"admin before 3.56", "3.55", f.admin, volumePath + "/" + f.adminProject + "/backups/detail?all_tenants=true", nil},
		{"admin", "3.56", f.admin, volumePath + "/" + f.adminProject + "/backups/detail?all_tenants=true",
			volume.Volume.UserID},
		{"member", "3.56", f.owner, projectPath + "/backups/detail", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := f.send(t, http.MethodGet, test.path, "",
				withVersion(test.headers, test.version), http.StatusOK)

			var listed struct {
				Backups []map[string]any `json:"backups"`
			}
			require.NoError(t, json.Unmarshal(data, &listed))
			require.Len(t, listed.Backups, 1)
			assert.Equal(t, test.userID, listed.Backups[0]["user_id"])
		})
	}
}
