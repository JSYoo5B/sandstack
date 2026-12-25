package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/servers.py
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/parameter_types.py
func TestComputeRequestValueFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, tc := range []struct{ version, method, path, body, message string }{
		{"2.37", http.MethodGet, "/servers?changes-since=a%0A", "", `. 'a\n' is not a 'date-time'`},
	} {
		status, _, data := computeVersionCall(t, instance, admin, tc.version, tc.method, tc.path, tc.body)

		require.Equal(t, http.StatusBadRequest, status, "%s: %s", tc.path, data)
		assert.Contains(t, faultMessage(t, data), tc.message, tc.path)
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/snapshots.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/validators.py
func TestVolumeRequestValueFaultsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	for _, tc := range []struct{ path, body, message string }{
		{"/snapshots", `{"snapshot":{"volume_id":"a\u0000b"}}`, `'a\x00b' is not valid`},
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
