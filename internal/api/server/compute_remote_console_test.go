package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/remoteconsoles"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	noVNCURLPrefix   = "http://127.0.0.1:6080/vnc_auto.html?path=%3Ftoken%3D"
	consoleTokenPath = "/os-console-auth-tokens/"
)

func TestGophercloudCreatesNovaRemoteConsole(t *testing.T) {
	instance := startServer(t, "")
	compute, err := openstack.NewComputeV2(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	compute.Microversion = "2.6"
	options := remoteconsoles.CreateOpts{
		Protocol: remoteconsoles.ConsoleProtocolVNC,
		Type:     remoteconsoles.ConsoleTypeNoVNC,
	}

	console, err := remoteconsoles.Create(t.Context(), compute, fixtureServerID, options).Extract()
	require.NoError(t, err)
	options.Protocol, options.Type = remoteconsoles.ConsoleProtocolSerial, remoteconsoles.ConsoleTypeSerial
	_, serialErr := remoteconsoles.Create(t.Context(), compute, fixtureServerID, options).Extract()

	assert.Equal(t, "vnc", console.Protocol)
	assert.Equal(t, "novnc", console.Type)
	assert.True(t, strings.HasPrefix(console.URL, noVNCURLPrefix), console.URL)
	assert.True(t, gophercloud.ResponseCodeIs(serialErr, http.StatusBadRequest), "%v", serialErr)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/remote_consoles.py#L45-L209
func TestNovaRemoteConsoleWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	call := func(token, version, path, body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+path, body,
			map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
	}
	create := "/servers/" + fixtureServerID + "/remote-consoles"
	action := "/servers/" + fixtureServerID + "/action"
	missing := "/servers/00000000-0000-0000-0000-000000000000"
	body := func(protocol, consoleType string) string {
		return fmt.Sprintf(`{"remote_console":{"protocol":%q,"type":%q}}`, protocol, consoleType)
	}

	status, _, data := call(token, "2.5", action, `{"os-getVNCConsole":{"type":"novnc"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	var legacy struct {
		Console map[string]string `json:"console"`
	}
	require.NoError(t, json.Unmarshal(data, &legacy))
	assert.Len(t, legacy.Console, 2)
	assert.Equal(t, "novnc", legacy.Console["type"])
	assert.True(t, strings.HasPrefix(legacy.Console["url"], noVNCURLPrefix), "%s", data)

	tests := []struct {
		name, token, version, path, body string
		status                           int
		kind, message                    string
	}{
		{"create before 2.6", token, "2.5", create, body("vnc", "novnc"),
			404, "itemNotFound", "The resource could not be found."},
		{"action from 2.6", token, "2.6", action, `{"os-getVNCConsole":{"type":"novnc"}}`,
			404, "itemNotFound", "The resource could not be found."},
		{"mks before 2.8", token, "2.7", create, body("mks", "webmks"), 400, "badRequest",
			"Invalid input for field/attribute protocol. Value: mks. " +
				"'mks' is not one of ['vnc', 'spice', 'serial', 'rdp']"},
		{"mks disabled", token, "2.8", create, body("mks", "webmks"),
			400, "badRequest", "Unavailable console type webmks."},
		{"spice disabled", token, "2.6", create, body("spice", "spice-html5"),
			400, "badRequest", "Unavailable console type spice-html5."},
		{"spice-direct before 2.99", token, "2.98", create, body("spice", "spice-direct"), 400, "badRequest",
			"Invalid input for field/attribute type. Value: spice-direct. 'spice-direct' is not one of " +
				"['novnc', 'xvpvnc', 'spice-html5', 'serial', 'rdp-html5', 'webmks']"},
		{"spice-direct disabled", token, "2.99", create, body("spice", "spice-direct"),
			400, "badRequest", "Unavailable console type spice-direct."},
		{"spice-direct on vnc", token, "2.99", create, body("vnc", "spice-direct"),
			400, "badRequest", "Invalid console type spice-direct"},
		{"rdp removed", token, "2.6", create, body("rdp", "rdp-html5"),
			400, "badRequest", "Unavailable console type rdp."},
		{"wrong vnc type", token, "2.6", create, body("vnc", "xvpvnc"),
			400, "badRequest", "Invalid console type xvpvnc"},
		{"missing type", token, "2.6", create, `{"remote_console":{"protocol":"vnc"}}`,
			400, "badRequest", "Invalid input for field/attribute remote_console. Value: {'protocol': 'vnc'}. " +
				"'type' is a required property"},
		{"unknown server", token, "2.6", missing + "/remote-consoles", body("rdp", "rdp-html5"),
			404, "itemNotFound", ""},
		{"reader", reader, "2.6", create, body("vnc", "novnc"), 403, "forbidden", ""},
		{"reader action before lookup", reader, "2.1", missing + "/action",
			`{"os-getSerialConsole":{"type":"serial"}}`, 403, "forbidden", ""},
		{"serial action disabled", token, "2.1", action, `{"os-getSerialConsole":{"type":"serial"}}`,
			400, "badRequest", "Unavailable console type serial."},
		{"spice action disabled", token, "2.1", action, `{"os-getSPICEConsole":{"type":"spice-html5"}}`,
			400, "badRequest", "Unavailable console type spice-html5."},
		{"rdp action", token, "2.1", action, `{"os-getRDPConsole":null}`, 400, "badRequest",
			"The server could not comply with the request since it is either malformed or otherwise incorrect."},
		{"uncaught console type", token, "2.1", action, `{"os-getVNCConsole":{"type":"xvpvnc"}}`,
			500, "computeFault", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, headers, data := call(test.token, test.version, test.path, test.body)

			requireNovaFault(t, test.status, test.kind, status, headers, data)
			if test.message != "" {
				assert.JSONEq(t, fmt.Sprintf(`{%q:{"code":%d,"message":%q}}`,
					test.kind, test.status, test.message), string(data))
			}
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/console_auth_tokens.py#L33-L109
func TestNovaConsoleAuthTokenWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	show := func(token, version, consoleToken string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodGet, computePath+consoleTokenPath+consoleToken, "",
			map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
	}
	status, _, data := request(t, instance, http.MethodPost,
		computePath+"/servers/"+fixtureServerID+"/remote-consoles",
		`{"remote_console":{"protocol":"vnc","type":"novnc"}}`,
		map[string]string{"X-Auth-Token": member, "OpenStack-API-Version": "compute 2.6"})
	require.Equal(t, http.StatusOK, status, "%s", data)
	var created struct {
		RemoteConsole struct{ URL string } `json:"remote_console"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	consoleToken := strings.TrimPrefix(created.RemoteConsole.URL, noVNCURLPrefix)

	status, _, data = show(admin, "2.31", consoleToken)

	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"console":{"instance_uuid":"`+fixtureServerID+`","host":"fakevncconsole.com",`+
		`"port":6969,"internal_access_path":"8f1f3c52-6f0e-4d3b-9a1e-2c7b5d4e9a10"}}`, string(data))

	status, _, data = show(admin, "2.99", consoleToken)
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.NotContains(t, string(data), "tls_port")
	status, _, data = show(admin, "2.98", consoleToken+"?extra=1")
	require.Equal(t, http.StatusOK, status, "%s", data)
	status, headers, data := show(member, "2.99", consoleToken+"?extra=1")
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, data)
	assert.JSONEq(t, `{"badRequest":{"code":400,`+
		`"message":"Additional properties are not allowed ('extra' was unexpected)"}}`, string(data))

	status, headers, data = show(admin, "2.30", consoleToken)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, data)
	status, headers, data = show(member, "2.31", consoleToken)
	requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, data)
	status, headers, data = show(admin, "2.31", "unknown")
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, data)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Token not found"}}`, string(data))

	compute, err := openstack.NewComputeV2(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	require.NoError(t, servers.Delete(t.Context(), compute, fixtureServerID).ExtractErr())
	status, headers, data = show(admin, "2.31", consoleToken)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, data)
}
