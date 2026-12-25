package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/instance_actions.py
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/parameter_types.py
func TestComputeRequestValueFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/11111111-2222-4333-8444-555555555555"
	hinted := `{"server":{"name":"a","flavorRef":"a","networks":"none"},` +
		`"os:scheduler_hints":{"target_cell":"` + strings.Repeat(" ", 256) + `"}}`
	tagged := `{"share":{"share_id":"11111111-2222-4333-8444-555555555555","tag":"` +
		strings.Repeat(" ", 256) + `"}}`

	for _, tc := range []struct{ version, method, path, body, message string }{
		{"2.37", http.MethodGet, "/servers?changes-since=a%0A", "", `. 'a\n' is not a 'date-time'`},
		{"2.58", http.MethodGet, server + "/os-instance-actions?limit=1&limit=zz", "",
			"Value: zz. 'zz' does not match '^[0-9]*$'"},
		{"2.58", http.MethodGet, server + "/os-instance-actions?limit=1&limit=2", "",
			"['1', '2'] is too long"},
		{"2.37", http.MethodPost, "/servers", hinted, "An invalid 'name' value was provided."},
		{"2.97", http.MethodPost, server + "/shares", tagged, "is too long"},
	} {
		status, _, data := computeVersionCall(t, instance, admin, tc.version, tc.method, tc.path, tc.body)

		require.Equal(t, http.StatusBadRequest, status, "%s: %s", tc.path, data)
		assert.Contains(t, faultMessage(t, data), tc.message, tc.path)
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/snapshots.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/volume_actions.py
func TestVolumeRequestValueFaultsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	for _, tc := range []struct{ path, body, message string }{
		{"/snapshots", `{"snapshot":{"volume_id":"a\u0000b"}}`, `'a\x00b' is not valid`},
		{"/volumes/missing/action",
			`{"os-volume_upload_image":{"image_name":"a","container_format":"a\u0000b"}}`,
			`'a\x00b' does not match`},
	} {
		data := f.adminRequest(t, http.MethodPost, tc.path, tc.body, http.StatusBadRequest)

		assert.Contains(t, faultMessage(t, data), tc.message, tc.path)
	}
}

func faultMessage(t *testing.T, data []byte) string {
	t.Helper()
	var faults map[string]struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(data, &faults), "%s", data)

	return faults["badRequest"].Message
}
