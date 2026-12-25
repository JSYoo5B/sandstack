package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const removedResourceBody = `{"computeFault":{"code":410,` +
	`"message":"This resource is no longer available.  No forwarding address is given."}}`

func removedCall(
	t *testing.T, instance *httptest.Server, token, method, path, body, contentType string,
) (int, []byte) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token}
	if contentType != "" {
		headers["Content-Type"] = contentType
	}
	status, _, response := request(t, instance, method, computePath+path, body, headers)
	return status, response
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/routes.py
func TestNovaRemovedResourcesAreGone(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	routes := []struct{ method, path string }{
		{http.MethodGet, "/os-agents"}, {http.MethodPost, "/os-agents"},
		{http.MethodPut, "/os-agents/1"}, {http.MethodDelete, "/os-agents/1"},
		{http.MethodGet, "/os-cells"}, {http.MethodPost, "/os-cells"},
		{http.MethodGet, "/os-cells/capacities"}, {http.MethodGet, "/os-cells/detail"},
		{http.MethodGet, "/os-cells/info"}, {http.MethodPost, "/os-cells/sync_instances"},
		{http.MethodGet, "/os-cells/1"}, {http.MethodPut, "/os-cells/1"}, {http.MethodDelete, "/os-cells/1"},
		{http.MethodGet, "/os-cells/1/capacities"},
		{http.MethodPost, "/os-certificates"}, {http.MethodGet, "/os-certificates/root"},
		{http.MethodGet, "/os-cloudpipe"}, {http.MethodPost, "/os-cloudpipe"},
		{http.MethodPut, "/os-cloudpipe/configure-project"},
		{http.MethodGet, "/os-fixed-ips/192.0.2.1"},
		{http.MethodGet, "/os-floating-ip-dns"}, {http.MethodPut, "/os-floating-ip-dns/example.com"},
		{http.MethodDelete, "/os-floating-ip-dns/example.com"},
		{http.MethodGet, "/os-floating-ip-dns/example.com/entries/a"},
		{http.MethodPut, "/os-floating-ip-dns/example.com/entries/a"},
		{http.MethodDelete, "/os-floating-ip-dns/example.com/entries/a"},
		{http.MethodGet, "/os-floating-ips-bulk"}, {http.MethodPost, "/os-floating-ips-bulk"},
		{http.MethodGet, "/os-floating-ips-bulk/host"}, {http.MethodPut, "/os-floating-ips-bulk/delete"},
		{http.MethodGet, "/os-fping"}, {http.MethodGet, "/os-fping/1"},
		{http.MethodPost, "/os-networks"}, {http.MethodPost, "/os-networks/add"},
		{http.MethodDelete, "/os-networks/1"}, {http.MethodDelete, "/os-networks/add"},
		{http.MethodGet, "/os-security-group-default-rules"},
		{http.MethodPost, "/os-security-group-default-rules"},
		{http.MethodGet, "/os-security-group-default-rules/1"},
		{http.MethodDelete, "/os-security-group-default-rules/1"},
		{http.MethodPost, "/os-tenant-networks"}, {http.MethodDelete, "/os-tenant-networks/1"},
		{http.MethodGet, server + "/consoles"}, {http.MethodPost, server + "/consoles"},
		{http.MethodGet, server + "/consoles/1"}, {http.MethodDelete, server + "/consoles/1"},
		{http.MethodGet, server + "/os-virtual-interfaces"},
	}
	for _, route := range routes {
		for _, prefix := range []string{"", "/" + projectID} {
			t.Run(route.method+" "+prefix+route.path, func(t *testing.T) {
				status, body := removedCall(t, instance, member, route.method, prefix+route.path, "", "")

				require.Equal(t, http.StatusGone, status, "%s", body)
				assert.JSONEq(t, removedResourceBody, string(body))
			})
		}
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L505-L660
func TestNovaRemovedResourcesCheckTheRequestFirst(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	const malformed = `{"badRequest":{"code":400,"message":"Malformed request body"}}`
	tests := []struct {
		name, method, path, body, contentType string
		status                                int
		want                                  string
	}{
		{"any JSON", http.MethodPost, "/os-agents", `[1]`, "application/json", 410, removedResourceBody},
		{"vendor type", http.MethodPost, "/os-agents", `{}`, "application/vnd.openstack.compute+json", 410,
			removedResourceBody},
		{"broken JSON", http.MethodPost, "/os-agents", `{`, "application/json", 400, malformed},
		{"unread body", http.MethodDelete, "/os-agents/1", `{`, "application/json", 410, removedResourceBody},
		{"content type", http.MethodGet, "/os-agents", "", "text/html", 415,
			`{"badMediaType":{"code":415,"message":"Unsupported Content-Type"}}`},
		{"reserve", http.MethodPost, "/os-fixed-ips/a/action", `{"reserve":null}`, "", 410, removedResourceBody},
		{"unreserve", http.MethodPost, "/os-fixed-ips/a/action", `{"unreserve":1}`, "", 410, removedResourceBody},
		{"disassociate", http.MethodPost, "/os-networks/1/action", `{"disassociate":null}`, "", 410,
			removedResourceBody},
		{"associate host", http.MethodPost, "/os-networks/1/action", `{"associate_host":"h"}`, "", 410,
			removedResourceBody},
		{"unknown action", http.MethodPost, "/os-networks/1/action", `{"reserve":null}`, "", 400,
			`{"badRequest":{"code":400,"message":"There is no such action: reserve"}}`},
		{"empty action", http.MethodPost, "/os-fixed-ips/a/action", "", "", 400, malformed},
		{"two actions", http.MethodPost, "/os-fixed-ips/a/action", `{"a":1,"b":2}`, "", 400, malformed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, body := removedCall(
				t, instance, member, test.method, test.path, test.body, test.contentType)

			require.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

func TestNovaRemovedResourcesRequireAToken(t *testing.T) {
	instance := startServer(t, "")

	status, body := removedCall(t, instance, "unknown", http.MethodGet, "/os-cells", "", "")

	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
}
