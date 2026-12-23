package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L527-L565
func TestNovaRemovedProxiesDecodeTheBodyFirst(t *testing.T) {
	call := hostAdminCall(t)
	for _, path := range []string{"/os-floating-ips", "/os-volumes", "/os-snapshots", "/os-baremetal-nodes"} {
		status, body := call(http.MethodPost, path, "2.36", "{")

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", path, body)
		assert.Contains(t, string(body), "Malformed request body", path)

		status, body = call(http.MethodPost, path, "2.36", `{}`)

		assert.Equal(t, http.StatusNotFound, status, "%s: %s", path, body)
	}

	status, body := call(http.MethodPost, "/os-baremetal-nodes", "2.1", "{")

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "Malformed request body")
}
