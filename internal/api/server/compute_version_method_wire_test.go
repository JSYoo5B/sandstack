package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L75-L128
func TestNovaVersionDocumentsAnswerEveryMethod(t *testing.T) {
	instance := startServer(t, "")
	for path, key := range map[string]string{
		"/compute": `"versions"`, "/compute/": `"versions"`,
		"/compute/v2.1": `"version"`, "/compute/v2.1/": `"version"`,
	} {
		for _, method := range []string{
			http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions,
		} {
			status, _, body := request(t, instance, method, path, "", nil)

			assert.Equal(t, http.StatusOK, status, "%s %s: %s", method, path, body)
			assert.Contains(t, string(body), key, "%s %s", method, path)
		}
		status, _, body := request(t, instance, http.MethodHead, path, "", nil)

		assert.Equal(t, http.StatusOK, status, path)
		assert.Empty(t, body, path)

		status, _, body = request(t, instance, http.MethodPost, path, "{", nil)

		assert.Equal(t, http.StatusBadRequest, status, path)
		assert.Contains(t, string(body), "Malformed request body", path)
		status, _, body = request(t, instance, http.MethodDelete, path, "{", nil)
		assert.Equal(t, http.StatusOK, status, "%s: %s", path, body)
		status, _, body = request(t, instance, http.MethodGet, path, "",
			map[string]string{"Content-Type": "application/xml"})
		assert.Equal(t, http.StatusUnsupportedMediaType, status, "%s: %s", path, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/api_version_request.py
func TestNovaHugeMicroversionIsEchoedAsRequested(t *testing.T) {
	instance := startServer(t, "")

	status, headers, body := request(t, instance, http.MethodGet, "/compute/v2.1/", "",
		map[string]string{"OpenStack-API-Version": "compute 2.99999999999999999999"})

	assert.Equal(t, http.StatusNotAcceptable, status)
	assert.Equal(t, "compute 2.99999999999999999999", headers.Get("OpenStack-API-Version"))
	assert.Contains(t, string(body), "Version 2.99999999999999999999 is not supported by the API.")
}
