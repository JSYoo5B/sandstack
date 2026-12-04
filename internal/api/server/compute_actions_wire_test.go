package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1480-L1481
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L247-L253
func TestNovaLockedServerConflictMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	server := computePath + "/servers/" + fixtureServerID
	status, _, body := request(t, instance, http.MethodPut, server+"/metadata/role",
		`{"meta":{"role":"web"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, server+"/action", `{"lock":null}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, probe := range []struct{ method, path, body string }{
		{http.MethodPost, server + "/action", `{"os-stop":null}`},
		{http.MethodPost, server + "/action", `{"reboot":{"type":"SOFT"}}`},
		{http.MethodPost, server + "/action", `{"pause":null}`},
		{http.MethodPost, server + "/action", `{"suspend":null}`},
		{http.MethodPost, server + "/metadata", `{"metadata":{"tier":"web"}}`},
		{http.MethodPut, server + "/metadata", `{"metadata":{"tier":"web"}}`},
		{http.MethodPut, server + "/metadata/tier", `{"meta":{"tier":"web"}}`},
		{http.MethodDelete, server + "/metadata/role", ""},
		{http.MethodDelete, server + "/os-volume_attachments/" + fixtureVolumeID, ""},
		{http.MethodDelete, server, ""},
	} {
		status, headers, body := request(t, instance, probe.method, probe.path, probe.body, auth)

		requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
		assert.JSONEq(t,
			`{"conflictingRequest":{"code":409,"message":"Instance `+fixtureServerID+` is locked"}}`,
			string(body), "%s %s %s", probe.method, probe.path, probe.body)
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5129-L5175
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/volume_attachments.py#L241-L249
func TestNovaDuplicateVolumeAttachmentWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := computePath + "/servers/" + fixtureServerID + "/os-volume_attachments"
	attach := `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`
	status, _, body := request(t, instance, http.MethodPost, path, attach, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodPost, path, attach, auth)

	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: volume `+fixtureVolumeID+
		` is already attached to instances: `+fixtureServerID+`"}}`, string(body))
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/volume_attachments.py#L152-L170
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/volume_attachments.py#L394-L425
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L718-L719
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L292-L301
func TestNovaVolumeAttachmentErrorMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	const missing = "00000000-0000-4000-8000-000000000000"
	path := computePath + "/servers/" + fixtureServerID + "/os-volume_attachments"
	notAttached := "Instance " + fixtureServerID + " is not attached to volume "
	devicePattern := `'(^/dev/x{0,1}[a-z]{0,1}d{0,1})([a-z]+)[0-9]*$'`

	for _, probe := range []struct {
		method, path, body string
		status             int
		kind, message      string
	}{
		{http.MethodGet, path + "/" + fixtureVolumeID, "", http.StatusNotFound, "itemNotFound",
			notAttached + fixtureVolumeID},
		{http.MethodGet, path + "/" + missing, "", http.StatusNotFound, "itemNotFound", notAttached + missing},
		{http.MethodDelete, path + "/" + fixtureVolumeID, "", http.StatusNotFound, "itemNotFound",
			notAttached + fixtureVolumeID},
		{http.MethodDelete, path + "/" + missing, "", http.StatusNotFound, "itemNotFound",
			"Volume " + missing + " could not be found."},
		{http.MethodPost, path, `{"volumeAttachment":{"volumeId":"` + missing + `"}}`, http.StatusNotFound,
			"itemNotFound", "Volume " + missing + " could not be found."},
		{http.MethodPost, path, `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `","device":"vdb"}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute device. Value: vdb. 'vdb' does not match " + devicePattern},
	} {
		status, headers, body := request(t, instance, probe.method, probe.path, probe.body, auth)

		requireNovaFault(t, probe.status, probe.kind, status, headers, body)
		expected, err := json.Marshal(map[string]any{probe.kind: map[string]any{"code": probe.status, "message": probe.message}})
		require.NoError(t, err)
		assert.JSONEq(t, string(expected), string(body), "%s %s %s", probe.method, probe.path, probe.body)
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/server_groups.py#L29-L43
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L292-L301
func TestNovaServerGroupPolicyEnumMessageWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	for _, probe := range []struct{ policy, message string }{
		{`"unknown"`, `Invalid input for field/attribute 0. Value: unknown. ` +
			`'unknown' is not one of ['anti-affinity', 'affinity']`},
		{`"it's"`, `Invalid input for field/attribute 0. Value: it's. ` +
			`\"it's\" is not one of ['anti-affinity', 'affinity']`},
	} {
		status, headers, body := request(t, instance, http.MethodPost, computePath+"/os-server-groups",
			`{"server_group":{"name":"group","policies":[`+probe.policy+`]}}`, auth)

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":"`+probe.message+`"}}`, string(body), probe.policy)
	}
}
