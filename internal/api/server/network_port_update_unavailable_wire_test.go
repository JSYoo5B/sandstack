package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func portUpdateUnavailableControlPath(id string) string {
	return "/_sandstack/network/ports/" + id + "/unavailable-update"
}

// The injected failure uses Neutron's generic service-unavailable wire format.
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/__init__.py
func requirePortUpdateUnavailableWire(t *testing.T, f portMACWireFixture, path, payload string) {
	t.Helper()
	status, headers, body := request(t, f.instance, http.MethodPut, path, payload, f.owner)

	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.Empty(t, headers.Get("Retry-After"))
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	assert.JSONEq(t, `{"NeutronError":{"type":"ServiceUnavailable",`+
		`"message":"The service is unavailable.","detail":""}}`, string(body))
}

func TestPortUpdateUnavailableValidationDoesNotConsumeWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	path := portsPath + "/" + port.ID
	control := portUpdateUnavailableControlPath(port.ID)
	for _, test := range []struct {
		name, suffix, body string
		status             int
		foreign            bool
	}{
		{name: "malformed JSON", body: `{"port":`, status: http.StatusBadRequest},
		{name: "missing wrapper", body: `{}`, status: http.StatusBadRequest},
		{name: "wrong field type", body: `{"port":{"admin_state_up":"false"}}`, status: http.StatusBadRequest},
		{name: "nonempty query", suffix: "?name=ignored", body: `{"port":{}}`, status: http.StatusBadRequest},
		{name: "invalid subnet address", body: fmt.Sprintf(
			`{"port":{"name":"must-not-persist","fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.255"}]}}`, f.subnetID),
			status: http.StatusBadRequest},
		{name: "foreign project", body: `{"port":{"name":"must-not-persist"}}`, status: http.StatusNotFound, foreign: true},
		{name: "denied explicit MAC", body: fmt.Sprintf(`{"port":{"mac_address":%q}}`, port.MAC), status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.send(t, http.MethodPut, control, "", adminHeaders, http.StatusNoContent)
			auth := f.owner
			if test.foreign {
				auth = f.target
			}

			f.send(t, http.MethodPut, path+test.suffix, test.body, auth, test.status)

			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
			requirePortUpdateUnavailableWire(t, f, path, `{"port":{}}`)
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodPut, path, `{"port":{}}`, f.owner, http.StatusOK)),
				"the accepted no-op consumes exactly one failure without revising the port")
		})
	}
}

func TestPortUpdateUnavailableIsolationAndAtomicityWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	path := portsPath + "/" + port.ID
	other := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath, f.payload("", ""), f.owner, http.StatusCreated))
	control := portUpdateUnavailableControlPath(port.ID)
	for range 2 {
		f.send(t, http.MethodPut, control, "", adminHeaders, http.StatusNoContent)
	}
	f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	f.list(t, f.owner)
	f.send(t, http.MethodPut, portsPath+"/"+other.ID, `{"port":{"name":"other-port-updated"}}`, f.owner, http.StatusOK)
	listed := f.list(t, f.owner)
	payload := fmt.Sprintf(`{"port":{"name":"retry-committed","fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.90"}]}}`, f.subnetID)

	requirePortUpdateUnavailableWire(t, f, path, payload)

	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
	assert.JSONEq(t, string(listed), string(f.list(t, f.owner)))
	// A separate create can claim the candidate IP, proving the failed update
	// published neither the replacement lease nor its other fields.
	candidate := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath, f.payload("", fmt.Sprintf(
		`,"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.90"}]`, f.subnetID)), f.owner, http.StatusCreated))
	f.send(t, http.MethodDelete, portsPath+"/"+candidate.ID, "", f.owner, http.StatusNoContent)
	updated := f.send(t, http.MethodPut, path, payload, f.owner, http.StatusOK)
	assert.JSONEq(t, fmt.Sprintf(`[{"subnet_id":%q,"ip_address":"10.66.0.90"}]`, f.subnetID),
		string(decodePortMACWire(t, updated).FixedIPs))
	assert.JSONEq(t, string(updated), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

func TestPortUpdateUnavailableCancellationWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	control := portUpdateUnavailableControlPath(port.ID)
	f.send(t, http.MethodPut, control, "", adminHeaders, http.StatusNoContent)
	for range 2 {
		f.send(t, http.MethodDelete, control, "", adminHeaders, http.StatusNoContent)
	}

	updated := f.send(t, http.MethodPut, portsPath+"/"+port.ID, `{"port":{}}`, f.owner, http.StatusOK)

	assert.JSONEq(t, string(baseline), string(updated))
}
