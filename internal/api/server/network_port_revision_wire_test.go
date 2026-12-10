package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const portRevisionScopeMessage = "Conditional port updates require name, description, admin_state_up, or mac_address and do not support fixed_ips."

func portRevisionWireNumber(t *testing.T, body []byte) int {
	t.Helper()
	var response struct {
		Port struct {
			Revision int `json:"revision_number"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	return response.Port.Revision
}

func portRevisionWireRequest(
	t *testing.T, f portMACWireFixture, path, payload, constraint string, auth map[string]string, status int,
) []byte {
	t.Helper()
	headers := map[string]string{"If-Match": constraint, "X-Auth-Token": auth["X-Auth-Token"]}
	actual, responseHeaders, body := request(t, f.instance, http.MethodPut, path, payload, headers)
	require.Equal(t, status, actual, "%s", body)
	requireJSON(t, responseHeaders)
	assert.Equal(t, "no-store", responseHeaders.Get("Cache-Control"))
	assert.NotEmpty(t, responseHeaders.Get("X-Openstack-Request-Id"))
	return body
}

func assertPortRevisionWireError(t *testing.T, body []byte, kind, message string) {
	t.Helper()
	want, err := json.Marshal(map[string]any{"NeutronError": map[string]string{
		"type": kind, "message": message, "detail": "",
	}})
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(body))
}

// Only ASCII header forms are exercised over HTTP; Unicode parsing is checked
// by the parser oracle independently of a native WSGI server's header decoding.
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/descriptors.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L46-L61
func TestPortRevisionHeaderAndNoopWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	path := portsPath + "/" + port.ID
	current := portRevisionWireNumber(t, baseline)
	for _, header := range []string{
		fmt.Sprintf("revision_number=%d", current),
		fmt.Sprintf(`"revision_number=%d"`, current),
		fmt.Sprintf("revision_number=+%d", current),
		"revision_number=0_" + strconv.Itoa(current),
	} {
		body := portRevisionWireRequest(t, f, path, `{"port":{"name":""}}`, header, f.owner, http.StatusOK)
		assert.JSONEq(t, string(baseline), string(body), "a matching scalar no-op must not revise the port")
	}
	for _, expected := range []string{strconv.Itoa(current + 1), "-999999999999999999999999999999999999999999"} {
		body := portRevisionWireRequest(t, f, path, `{"port":{"admin_state_up":true}}`,
			"revision_number="+expected, f.owner, http.StatusPreconditionFailed)
		assertPortRevisionWireError(t, body, "RevisionNumberConstraintFailed",
			fmt.Sprintf("Constrained to %s, but current revision is %d", expected, current))
	}
	for _, header := range []string{`W/"revision_number=-1"`, "*", `"unrelated"`, "garbage"} {
		body := portRevisionWireRequest(t, f, path, `{"port":{}}`, header, f.owner, http.StatusOK)
		assert.JSONEq(t, string(baseline), string(body), "an ignored tag must not activate the conditional-update profile")
	}
	for _, test := range []struct{ header, message string }{
		{"revision_number=not-an-integer", "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."},
		{`"revision_number=1", "revision_number=2"`, "Bad if-match request: Multiple revision_number etags are not supported.."},
	} {
		body := portRevisionWireRequest(t, f, path, `{"port":{"name":""}}`, test.header, f.owner, http.StatusBadRequest)
		assertPortRevisionWireError(t, body, "BadRequest", test.message)
	}
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

// These profile rejections are SandStack scope boundaries, not native errors.
func TestPortRevisionSupportedUpdateScopeWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	path := portsPath + "/" + port.ID
	header := fmt.Sprintf("revision_number=%d", portRevisionWireNumber(t, baseline))
	for _, payload := range []string{
		`{"port":{}}`,
		`{"port":{"allowed_address_pairs":[]}}`,
		`{"port":{"security_groups":[]}}`,
		`{"port":{"extra_dhcp_opts":[]}}`,
		`{"port":{"name":"","fixed_ips":[]}}`,
		fmt.Sprintf(`{"port":{"name":"","fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.20"}]}}`, f.subnetID),
	} {
		body := portRevisionWireRequest(t, f, path, payload, header, f.owner, http.StatusBadRequest)
		assertPortRevisionWireError(t, body, "BadRequest", portRevisionScopeMessage)
		assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
	}
}

// Native target/policy, uniqueness and revision checks have observable ordering.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/services/revisions/revision_plugin.py
func TestPortRevisionErrorPrecedenceAndAtomicityWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	manager := newPortMACManagerClient(t, f.instance, f.ownerProject)
	managerAuth := map[string]string{"X-Auth-Token": manager.TokenID}
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	path := portsPath + "/" + port.ID
	other := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath,
		f.payload(`"02:aa:bb:cc:dd:02"`, ""), f.owner, http.StatusCreated))
	current := portRevisionWireNumber(t, baseline)
	matching, stale := fmt.Sprintf("revision_number=%d", current), fmt.Sprintf("revision_number=%d", current+1)
	badHeader := "revision_number=invalid"
	missingGroup := fmt.Sprintf(`{"port":{"name":"must-not-persist","security_groups":[%q]}}`, portMACWireMissingID)
	for _, test := range []struct {
		name, path, payload, header string
		auth                        map[string]string
		status                      int
		kind, message               string
	}{
		{"MAC syntax before header", path, `{"port":{"mac_address":"not-a-mac"}}`, badHeader, f.owner,
			http.StatusBadRequest, "HTTPBadRequest", "Invalid input for mac_address. Reason: 'not-a-mac' is not a valid MAC address."},
		{"header before MAC policy", path, fmt.Sprintf(`{"port":{"mac_address":%q}}`, port.MAC), badHeader, f.owner,
			http.StatusBadRequest, "BadRequest", "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."},
		{"header before target", portsPath + "/" + portMACWireMissingID, `{"port":{"name":"x"}}`, badHeader, f.owner,
			http.StatusBadRequest, "BadRequest", "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."},
		{"MAC policy before revision", path, fmt.Sprintf(`{"port":{"mac_address":%q}}`, port.MAC), stale, f.owner,
			http.StatusForbidden, "PolicyNotAuthorized", "(rule:update_port and rule:update_port:mac_address) is disallowed by policy"},
		{"missing target before revision", portsPath + "/" + portMACWireMissingID, `{"port":{"name":"x"}}`, stale, f.owner,
			http.StatusNotFound, "PortNotFound", "Port " + portMACWireMissingID + " could not be found."},
		{"foreign target before revision", path, `{"port":{"name":"x"}}`, stale, f.target,
			http.StatusNotFound, "PortNotFound", "Port " + port.ID + " could not be found."},
		{"duplicate MAC before revision", path, fmt.Sprintf(`{"port":{"mac_address":%q,"name":"must-not-persist"}}`, other.MAC), stale, managerAuth,
			http.StatusConflict, "MacAddressInUse", fmt.Sprintf(
				"Unable to complete operation for network %s. The mac address %s is in use.", f.networkID, other.MAC)},
		{"revision before missing security group", path, missingGroup, stale, f.owner,
			http.StatusPreconditionFailed, "RevisionNumberConstraintFailed", fmt.Sprintf("Constrained to %d, but current revision is %d", current+1, current)},
		{"matching revision reaches security group", path, missingGroup, matching, f.owner,
			http.StatusNotFound, "SecurityGroupNotFound", "Security group " + portMACWireMissingID + " could not be found."},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := portRevisionWireRequest(t, f, test.path, test.payload, test.header, test.auth, test.status)

			assertPortRevisionWireError(t, body, test.kind, test.message)
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
		})
	}
}
