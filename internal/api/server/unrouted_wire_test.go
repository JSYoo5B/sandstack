package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnroutedRequestsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	const (
		notFound = `{"message": "The resource could not be found.<br /><br />\n\n\n", ` +
			`"code": "404 Not Found", "title": "Not Found"}`
		notAllowed = `{"message": "The method PUT is not allowed for this resource. <br /><br />\n", ` +
			`"code": "405 Method Not Allowed", "title": "Method Not Allowed"}`
		neutronNotFound = `{"NeutronError":{"type":"HTTPNotFound",` +
			`"message":"The resource could not be found.","detail":""}}`
	)
	cases := []struct {
		name, method, path string
		status             int
		allow, body        string
	}{
		{"nova path", http.MethodGet, "/compute/v2.1/nope", 404, "", notFound},
		{"nova method", http.MethodPut, "/compute/v2.1/servers", 404, "", notFound},
		{"cinder path", http.MethodGet, "/volume/v3/p/q/r", 404, "", notFound},
		{"cinder method", http.MethodPut, "/volume/v3/p/volumes", 404, "", notFound},
		{"glance path", http.MethodGet, "/image/v2/nope", 404, "", notFound},
		{"glance collection", http.MethodPut, "/image/v2/images", 405, "GET, POST", notAllowed},
		{"glance item", http.MethodPut, "/image/v2/images/i", 405, "GET, PATCH, DELETE", notAllowed},
		{"neutron path", http.MethodGet, "/network/v2.0/nope", 404, "", neutronNotFound},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			status, headers, body := request(t, instance, testCase.method, testCase.path, "",
				map[string]string{"X-Auth-Token": token, "Accept": "application/json"})

			require.Equal(t, testCase.status, status, "%s", body)
			assert.Equal(t, testCase.allow, headers.Get("Allow"))
			assert.JSONEq(t, testCase.body, string(body))
			assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))

			status, headers, body = request(t, instance, testCase.method, testCase.path, "",
				map[string]string{"X-Auth-Token": "unknown"})

			assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
			assert.Empty(t, headers.Get("Allow"))
		})
	}
}

func TestUnroutedRequestsOutsideVersionedPathsWire(t *testing.T) {
	instance := startServer(t, "")

	status, _, _ := request(t, instance, http.MethodGet, "/nope", "", nil)
	assert.Equal(t, http.StatusNotFound, status)

	status, headers, _ := request(t, instance, http.MethodPut, "/_sandstack/health", "", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
	assert.Equal(t, []string{http.MethodGet}, headers.Values("Allow"))
}
