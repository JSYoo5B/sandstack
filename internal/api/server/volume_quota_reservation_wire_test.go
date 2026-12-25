package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L45-L60
func TestVolumeQuotaPendingExtensionReservationWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	wire := memberGroupWire(t, f)
	status, _, data := wire.call(http.MethodPost, "/volumes", "", `{"volume":{"size":1}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	completed, _, data := request(t, f.instance, http.MethodPut, volumeCompleteCreatePath(created.Volume.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, completed, "%s", data)
	extended, _, data := wire.call(http.MethodPost, "/volumes/"+created.Volume.ID+"/action", "",
		`{"os-extend":{"new_size":4}}`)
	require.Equal(t, http.StatusAccepted, extended, "%s", data)

	_, _, usage := wire.call(http.MethodGet, "/os-quota-sets/"+f.project+"?usage=true", "", "")
	f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, `{"quota_set":{"gigabytes":100}}`, http.StatusOK)
	below := f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, `{"quota_set":{"gigabytes":4}}`,
		http.StatusBadRequest)

	var shown struct {
		Set map[string]json.RawMessage `json:"quota_set"`
	}
	require.NoError(t, json.Unmarshal(usage, &shown))
	assert.JSONEq(t, `{"limit":1000,"in_use":2,"reserved":3}`, string(shown.Set["gigabytes"]))
	assert.Contains(t, string(below), "Current usage is 5 and the requested limit is 4.")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/quotas.py#L20-L31
func TestVolumeQuotaSetOfAnotherTypeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, ``, http.StatusInternalServerError)
	for body, expected := range map[string]string{
		`{"quota_set":[]}`:        "[] is not of type 'object'",
		`{"quota_set":null}`:      "None is not of type 'object'",
		`{"quota_set":"volumes"}`: "'volumes' is not of type 'object'",
	} {
		response := f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, body, http.StatusBadRequest)

		assert.Contains(t, string(response), expected)
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L1710-L1734
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/exception.py#L660-L664
func TestVolumeQuotaUsageOverflowWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	wire := memberGroupWire(t, f)
	f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project,
		`{"quota_set":{"gigabytes":-1,"gigabytes_standard":-1}}`, http.StatusOK)

	status, _, data := wire.call(http.MethodPost, "/volumes", "", `{"volume":{"size":2147483647}}`)

	require.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", data)
	assert.Contains(t, string(data), "Quota usage would overflow for resources: "+
		"['gigabytes', 'gigabytes_standard']. The requested operation would exceed the maximum allowed "+
		"value (2147483647) for quota tracking.")
}
