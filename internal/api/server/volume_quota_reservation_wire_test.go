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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L241-L261
func TestVolumeQuotaSetOfAnotherTypeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	for _, body := range []string{`{"quota_set":[]}`, `{"quota_set":null}`, `{"quota_set":"volumes"}`} {
		f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, body, http.StatusInternalServerError)
	}
}
