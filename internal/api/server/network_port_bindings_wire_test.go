package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	internalErrorMessage = "Request Failed: internal server error while processing your request."

	boundBinding = `{"host":"sandstack","vif_type":"ovs","vnic_type":"normal","status":%q,"profile":{},` +
		`"vif_details":{"port_filter":true,"connectivity":"l2","ovs_create_tap":true,"bridge_name":"br-int",` +
		`"datapath_type":"system"}}`
	unboundBinding = `{"host":%q,"vif_type":"unbound","vnic_type":"normal","status":%q,"profile":{},"vif_details":{}}`
)

type portBindingsFixture struct {
	instance *httptest.Server
	admin    string
	service  string
	member   string
}

func newPortBindingsFixture(t *testing.T) portBindingsFixture {
	t.Helper()
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	return portBindingsFixture{
		instance: instance,
		admin:    issueAdminToken(t, instance, "").ID,
		service:  computeRoleToken(t, instance, tokenProjectID(t, owner), "service"),
		member:   owner.Token(),
	}
}

func (f portBindingsFixture) send(t *testing.T, method, path, body, token string) (int, string) {
	t.Helper()
	status, data := networkPolicySend(t, f.instance, method, path, body, token)
	return status, string(data)
}

func (f portBindingsFixture) port(t *testing.T, attributes string) string {
	t.Helper()
	return portsPath + "/" + createPolicyNetworkResource(t, f.instance, portsPath, fmt.Sprintf(
		`{"port":{"network_id":%q,"device_owner":"compute:nova","device_id":"instance"%s}}`,
		fixtureNetworkID, attributes), f.admin)
}

func (f portBindingsFixture) attributes(t *testing.T, port string) map[string]any {
	t.Helper()
	status, data := f.send(t, http.MethodGet, port, "", f.admin)
	require.Equal(t, http.StatusOK, status, data)
	var shown struct {
		Port map[string]any `json:"port"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &shown))
	return shown.Port
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2828-L3018
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/tests/unit/plugins/ml2/test_port_binding.py#L620-L653
func TestPortBindingLifecycleWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	port := f.port(t, "")
	id := port[len(portsPath)+1:]
	bindings := port + "/bindings"
	body := `{"binding":{"host":"sandstack"}}`
	bound := func(status string) string { return fmt.Sprintf(boundBinding, status) }
	unbound := func(status string) string { return fmt.Sprintf(unboundBinding, "", status) }
	list := func() string {
		status, data := f.send(t, http.MethodGet, bindings, "", f.admin)
		require.Equal(t, http.StatusOK, status, data)
		return data
	}
	assert.JSONEq(t, `{"bindings":[`+unbound("ACTIVE")+`]}`, list())
	before := f.attributes(t, port)

	status, data := f.send(t, http.MethodPost, bindings, body, f.service)
	require.Equal(t, http.StatusCreated, status, data)
	assert.JSONEq(t, `{"binding":`+bound("INACTIVE")+`}`, data)
	assert.JSONEq(t, `{"bindings":[`+unbound("ACTIVE")+`,`+bound("INACTIVE")+`]}`, list())
	assert.Equal(t, "", f.attributes(t, port)["binding:host_id"])
	assert.Greater(t, f.attributes(t, port)["revision_number"], before["revision_number"])

	status, data = f.send(t, http.MethodPost, bindings, body, f.service)
	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, neutronError("PortBindingAlreadyExists",
		"Binding for port "+id+" on host sandstack already exists."), data)

	status, data = f.send(t, http.MethodPut, bindings+"/sandstack/activate", "", f.service)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, bound("ACTIVE"), data)
	assert.JSONEq(t, `{"bindings":[`+unbound("INACTIVE")+`,`+bound("ACTIVE")+`]}`, list())
	active := f.attributes(t, port)
	assert.Equal(t, "sandstack", active["binding:host_id"])
	assert.Equal(t, "ovs", active["binding:vif_type"])
	assert.Equal(t, "ACTIVE", active["status"])

	status, data = f.send(t, http.MethodPut, bindings+"/sandstack/activate", "", f.service)
	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, neutronError("PortBindingAlreadyActive",
		"Binding for port "+id+" on host sandstack is already active."), data)

	status, data = f.send(t, http.MethodDelete, bindings+"/sandstack", "", f.service)
	require.Equal(t, http.StatusNoContent, status, data)
	deleted := f.attributes(t, port)
	for _, attribute := range []string{"host_id", "vif_type", "vif_details", "vnic_type", "profile"} {
		assert.NotContains(t, deleted, "binding:"+attribute)
	}
	status, data = f.send(t, http.MethodPut, port, `{"port":{"name":"x"}}`, f.admin)
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, neutronError("PortNotFound", "Port "+id+" could not be found."), data)

	status, data = f.send(t, http.MethodPost, bindings, body, f.service)
	require.Equal(t, http.StatusCreated, status, data)
	assert.JSONEq(t, `{"binding":`+bound("ACTIVE")+`}`, data)
	assert.Equal(t, "sandstack", f.attributes(t, port)["binding:host_id"])
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1389-L1397
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/tests/unit/plugins/ml2/test_port_binding.py#L554-L562
func TestPortBindingFailsOnUnknownHostWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	port := f.port(t, "")
	id := port[len(portsPath)+1:]
	failure := func(host string) string {
		return neutronError("PortBindingError",
			"Binding for port "+id+" on host "+host+" could not be created or updated.")
	}
	for host, binding := range map[string]string{
		"elsewhere": `"host":"elsewhere"`,
		"sandstack": `"host":"sandstack","vnic_type":"direct"`,
	} {
		status, data := f.send(t, http.MethodPost, port+"/bindings", `{"binding":{`+binding+`}}`, f.service)

		assert.Equal(t, http.StatusInternalServerError, status)
		assert.JSONEq(t, failure(host), data)
	}
	status, data := f.send(t, http.MethodGet, port+"/bindings", "", f.admin)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, `{"bindings":[`+fmt.Sprintf(unboundBinding, "", "ACTIVE")+`]}`, data)

	bound := f.port(t, `,"binding:host_id":"sandstack"`)
	id = bound[len(portsPath)+1:]
	status, data = f.send(t, http.MethodPut, bound+"/bindings/sandstack", `{"binding":{"host":"elsewhere"}}`, f.admin)

	assert.Equal(t, http.StatusInternalServerError, status)
	assert.JSONEq(t, failure("sandstack"), data)
	assert.Equal(t, "elsewhere", f.attributes(t, bound)["binding:host_id"])
	assert.Equal(t, "binding_failed", f.attributes(t, bound)["binding:vif_type"])
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2910-L2994
func TestPortBindingStaysClearedUntilReboundWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	port := f.port(t, `,"binding:host_id":"elsewhere"`)
	bindings := port + "/bindings"
	status, data := f.send(t, http.MethodPost, bindings, `{"binding":{"host":"sandstack"}}`, f.service)
	require.Equal(t, http.StatusCreated, status, data)
	status, data = f.send(t, http.MethodPut, bindings+"/sandstack", `{"binding":{"profile":{"a":1}}}`, f.admin)
	require.Equal(t, http.StatusOK, status, data)
	assert.Contains(t, data, `"profile":{"a":1}`)
	status, data = f.send(t, http.MethodPut, bindings+"/sandstack", `{"binding":{"vnic_type":"normal"}}`, f.admin)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, `{"binding":`+fmt.Sprintf(boundBinding, "INACTIVE")+`}`, data)
	status, data = f.send(t, http.MethodPut, bindings+"/sandstack/activate", "", f.service)
	require.Equal(t, http.StatusOK, status, data)

	status, data = f.send(t, http.MethodGet, bindings+"/elsewhere", "", f.service)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, `{"binding":`+fmt.Sprintf(unboundBinding, "elsewhere", "INACTIVE")+`}`, data)
	status, data = f.send(t, http.MethodPut, bindings+"/elsewhere", `{"binding":{"profile":{"a":1}}}`, f.admin)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.JSONEq(t, neutronError("HTTPInternalServerError", internalErrorMessage), data)

	status, data = f.send(t, http.MethodPut, bindings+"/elsewhere/activate", "", f.service)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, fmt.Sprintf(unboundBinding, "elsewhere", "ACTIVE"), data)
	status, data = f.send(t, http.MethodPut, bindings+"/sandstack/activate", "", f.service)
	require.Equal(t, http.StatusOK, status, data)
	assert.JSONEq(t, fmt.Sprintf(unboundBinding, "sandstack", "ACTIVE"), data)
	assert.Equal(t, "DOWN", f.attributes(t, port)["status"])
	status, data = f.send(t, http.MethodPut, port, `{"port":{"name":"rebound"}}`, f.admin)
	require.Equal(t, http.StatusOK, status, data)
	assert.Equal(t, "ovs", f.attributes(t, port)["binding:vif_type"])
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/port_bindings.py
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L331-L376
func TestPortBindingPolicyWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	bindings := f.port(t, `,"binding:host_id":"sandstack"`) + "/bindings"
	body := `{"binding":{"host":"sandstack"}}`
	notFound := neutronError("HTTPNotFound", "The resource could not be found.")
	forbidden := func(rule string) string {
		return neutronError("PolicyNotAuthorized", "rule:"+rule+" is disallowed by policy")
	}
	noProject := neutronError("PolicyCheckError", "Failed to check policy project_id:%(project_id)s because "+
		"Unable to verify match:%(project_id)s as the parent resource: project was not found.")
	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		want                            string
	}{
		{"member lists", http.MethodGet, "", "", f.member, http.StatusOK, `{"bindings":[]}`},
		{"member shows", http.MethodGet, "/sandstack", "", f.member, http.StatusNotFound, notFound},
		{"member creates", http.MethodPost, "", body, f.member, http.StatusForbidden, forbidden("create_port_binding")},
		{"admin creates", http.MethodPost, "", body, f.admin, http.StatusForbidden, forbidden("create_port_binding")},
		{"member updates", http.MethodPut, "/sandstack", body, f.member, http.StatusInternalServerError, noProject},
		{"service updates", http.MethodPut, "/sandstack", body, f.service, http.StatusInternalServerError, noProject},
		{"member deletes", http.MethodDelete, "/sandstack", "", f.member, http.StatusNotFound, notFound},
		{"admin deletes", http.MethodDelete, "/sandstack", "", f.admin, http.StatusForbidden, forbidden("delete_port_binding")},
		{"member activates", http.MethodPut, "/sandstack/activate", "", f.member, http.StatusNotFound, notFound},
		{"admin activates", http.MethodPut, "/sandstack/activate", "", f.admin, http.StatusForbidden, forbidden("activate")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := f.send(t, test.method, bindings+test.path, test.body, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, data)
		})
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/portbindings_extended.py#L74-L120
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2776-L2783
func TestPortBindingRefusalsWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	port := f.port(t, "") + "/bindings"
	id := createPolicyNetworkResource(t, f.instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, fixtureNetworkID), f.admin)
	missing := "00000000-0000-4000-8000-000000000000"
	bad := func(message string) string { return neutronError("HTTPBadRequest", message) }
	crash := neutronError("HTTPInternalServerError", internalErrorMessage)
	owner := neutronError("BadRequest", "Bad port request: Invalid port "+id+
		". Operation only valid on compute and shared filesystem ports.")
	for _, test := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"no host", http.MethodPost, port, `{"binding":{"vnic_type":"normal"}}`, http.StatusBadRequest,
			bad("Failed to parse request. Required attribute 'host' not specified")},
		{"bulk", http.MethodPost, port, `{"bindings":[{"host":"a"}]}`, http.StatusBadRequest,
			bad("Bulk operation not supported")},
		{"read-only status", http.MethodPost, port, `{"binding":{"host":"a","status":"ACTIVE"}}`, http.StatusBadRequest,
			bad("Attribute 'status' not allowed in POST")},
		{"VNIC type", http.MethodPost, port, `{"binding":{"host":"a","vnic_type":"x"}}`, http.StatusBadRequest,
			bad("Invalid input for vnic_type. Reason: x is not in valid_values.")},
		{"profile", http.MethodPost, port, `{"binding":{"host":"a","profile":"x"}}`, http.StatusBadRequest,
			bad("Invalid input for profile. Reason: 'x' is not a dictionary.")},
		{"sort key", http.MethodGet, port + "?sort_key=host&sort_dir=asc", "", http.StatusBadRequest,
			bad("['host'] is invalid attribute for sort_keys")},
		{"filter", http.MethodGet, port + "?profile=x", "", http.StatusBadRequest,
			bad("['profile'] is invalid attribute for filtering")},
		{"marker", http.MethodGet, port + "?limit=1&marker=a", "", http.StatusInternalServerError, crash},
		{"other owner", http.MethodGet, portsPath + "/" + id + "/bindings", "", http.StatusBadRequest, owner},
		{"create for other owner", http.MethodPost, portsPath + "/" + id + "/bindings", `{"binding":{"host":"a"}}`,
			http.StatusBadRequest, owner},
		{"missing port", http.MethodGet, portsPath + "/" + missing + "/bindings", "", http.StatusNotFound,
			neutronError("PortNotFound", "Port "+missing+" could not be found.")},
		{"create on missing port", http.MethodPost, portsPath + "/" + missing + "/bindings",
			`{"binding":{"host":"a"}}`, http.StatusInternalServerError, crash},
		{"missing binding", http.MethodDelete, port + "/a", "", http.StatusNotFound, neutronError("PortBindingNotFound",
			"Binding for port "+port[len(portsPath)+1:len(port)-len("/bindings")]+" for host a could not be found.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := f.send(t, test.method, test.path, test.body, f.service)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, data)
		})
	}

	bindings := f.port(t, "") + "/bindings"
	status, data := f.send(t, http.MethodPost, bindings, `{"binding":{"host":"sandstack"}}`, f.service)
	require.Equal(t, http.StatusCreated, status, data)
	status, data = f.send(t, http.MethodPut, bindings+"/sandstack/activate", `{}`, f.service)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.JSONEq(t, crash, data)
	status, _, refused := request(t, f.instance, http.MethodPut, bindings+"/sandstack/activate", "",
		map[string]string{"X-Auth-Token": f.service, "If-Match": "revision_number=1"})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("BadRequest",
		"Bad bindings request: Revision matching not supported for this resource."), string(refused))
	status, data = f.send(t, http.MethodGet, bindings+"?status=INACTIVE&fields=host", "", f.service)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"bindings":[{"host":"sandstack"}]}`, data)
}
