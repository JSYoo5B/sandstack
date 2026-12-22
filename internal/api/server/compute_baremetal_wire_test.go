package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/baremetal_nodes.py
func TestNovaBaremetalAndShareRoutesWithoutTheirServices(t *testing.T) {
	call := hostAdminCall(t)
	const nodes = "/os-baremetal-nodes"
	tests := []struct {
		method, path, version, body string
		status                      int
		message                     string
	}{
		{http.MethodGet, nodes, "2.35", "", 500, "nova.exception.ServiceUnavailable"},
		{http.MethodGet, nodes + "/a", "2.35", "", 500, "nova.exception.ServiceUnavailable"},
		{http.MethodPost, nodes, "2.35", `{}`, 400, "node-create"},
		{http.MethodDelete, nodes + "/a", "2.35", "", 400, "node-delete"},
		{http.MethodPost, nodes + "/a/action", "2.35", `{"add_interface":{}}`, 400, "port-create"},
		{http.MethodPost, nodes + "/a/action", "2.35", `{"reboot":{}}`, 400, "There is no such action: reboot"},
		{http.MethodGet, nodes, "2.36", "", 404, "could not be found"},
		{http.MethodGet, "/servers/" + fixtureServerID + "/shares", "2.96", "", 404, `"itemNotFound"`},
		{http.MethodDelete, "/servers/a/shares/b", "2.96", "", 404, `"itemNotFound"`},
	}
	for _, test := range tests {
		status, body := call(test.method, test.path, test.version, test.body)

		assert.Equal(t, test.status, status, "%s %s: %s", test.method, test.path, body)
		assert.Contains(t, string(body), test.message, "%s %s", test.method, test.path)
	}
}
