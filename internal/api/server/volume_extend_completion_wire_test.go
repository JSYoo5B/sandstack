package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L202-L213
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/admin_actions.py#L134-L147
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_actions.py#L129-L138
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1684-L1704
func TestVolumeExtendCompletionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	administered := volumePath + "/" + f.adminProject + "/volumes/" + fixtureVolumeID
	at := func(version string, headers map[string]string) map[string]string {
		return map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume " + version}
	}
	complete := `{"os-extend_volume_completion":{"error":false}}`
	status := func() string {
		var detail struct {
			Volume struct {
				Status string `json:"status"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, owned, "", f.owner, http.StatusOK), &detail))
		return detail.Volume.Status
	}
	fault := func(t *testing.T, body []byte, kind string, code int, message string) {
		t.Helper()
		assert.JSONEq(t, `{"`+kind+`":{"code":`+strconv.Itoa(code)+`,"message":`+jsonString(t, message)+`}}`,
			string(body))
	}

	t.Run("schema", func(t *testing.T) {
		body := f.send(t, http.MethodPost, administered+"/action", `{"os-extend_volume_completion":{"error":1}}`,
			at("3.71", f.admin), http.StatusBadRequest)

		fault(t, body, "badRequest", http.StatusBadRequest,
			"Invalid input for field/attribute error. Value: 1. 1 is not of type 'string', 'null', 'boolean'")
	})
	t.Run("unknown volume", func(t *testing.T) {
		body := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/volumes/"+missingSourceID+"/action",
			complete, at("3.71", f.admin), http.StatusNotFound)

		fault(t, body, "itemNotFound", http.StatusNotFound, "Volume "+missingSourceID+" could not be found.")
	})
	t.Run("member", func(t *testing.T) {
		body := f.send(t, http.MethodPost, owned+"/action", complete, at("3.71", f.owner), http.StatusForbidden)

		assertCinderPolicyRefusal(t, body, "volume_extension:volume_admin_actions:extend_volume_completion")
	})
	for _, version := range []string{"3.0", "3.71"} {
		t.Run("not extending at "+version, func(t *testing.T) {
			body := f.send(t, http.MethodPost, administered+"/action", `{"os-extend_volume_completion":{}}`,
				at(version, f.admin), http.StatusBadRequest)

			fault(t, body, "badRequest", http.StatusBadRequest, "Invalid volume: Volume is not being extended.")
		})
	}

	f.send(t, http.MethodPost, owned+"/action", `{"os-extend":{"new_size":2}}`, f.owner, http.StatusAccepted)
	body := f.send(t, http.MethodPost, administered+"/action", complete, at("3.71", f.admin), http.StatusBadRequest)

	fault(t, body, "badRequest", http.StatusBadRequest,
		"Invalid volume: Required volume admin metadata is malformed or missing.")
	assert.Equal(t, "extending", status())
}
