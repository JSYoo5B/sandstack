package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	healthText = "text/plain; charset=UTF-8"
	healthHTML = "<HTML>\n<HEAD><TITLE>Healthcheck Status</TITLE></HEAD>\n<BODY>\n\n" +
		"<H2>Result of 1 checks:</H2>\n" +
		"<TABLE bgcolor=\"#ffffff\" border=\"1\">\n<TBODY>\n<TR>\n\n<TH>\nReason\n</TH>\n</TR>\n" +
		"<TR>\n\n    <TD>OK</TD>\n\n</TR>\n</TBODY>\n</TABLE>\n<HR></HR>\n\n</BODY>\n</HTML>"
)

func TestHealthcheckServicesWire(t *testing.T) {
	instance := startServer(t, "")
	services := map[string]struct {
		text, json string
		requestID  bool
	}{
		"/network/healthcheck":  {text: "OK", json: "[\n        \"OK\"\n    ]"},
		"/image/healthcheck":    {text: "OK", json: "[\n        \"OK\"\n    ]"},
		"/volume/healthcheck":   {text: "OK", json: "[\n        \"OK\"\n    ]", requestID: true},
		"/identity/healthcheck": {json: "[]", requestID: true},
	}
	// oslo.middleware 8.2.0 Healthcheck.
	// https://github.com/openstack/oslo.middleware/blob/464357252b64453aafec004b8c08983907ac7c86/oslo_middleware/healthcheck/__init__.py
	for path, expected := range services {
		for _, suffix := range []string{"", "/", "/nested"} {
			status, headers, body := request(t, instance, http.MethodGet, path+suffix, "", nil)

			require.Equal(t, http.StatusOK, status, path+suffix)
			assert.Equal(t, healthText, headers.Get("Content-Type"), path+suffix)
			assert.Equal(t, expected.text, string(body), path+suffix)
			assert.Equal(t, expected.requestID, headers.Get("X-Openstack-Request-Id") != "", path+suffix)
			assert.Empty(t, headers.Get("Vary"), path+suffix)
		}

		status, headers, body := request(t, instance, http.MethodGet, path, "",
			map[string]string{"Accept": "application/json", "X-Auth-Token": "unknown"})

		require.Equal(t, http.StatusOK, status, path)
		assert.Equal(t, "application/json", headers.Get("Content-Type"), path)
		assert.Equal(t, "{\n    \"detailed\": false,\n    \"reasons\": "+expected.json+"\n}", string(body), path)
	}
}

func TestHealthcheckMethodsAndNegotiationWire(t *testing.T) {
	instance := startServer(t, "")
	const path = "/network/healthcheck"

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		status, _, body := request(t, instance, method, path, "not json", nil)

		assert.Equal(t, http.StatusOK, status, method)
		assert.Equal(t, "OK", string(body), method)
	}

	status, headers, body := request(t, instance, http.MethodHead, path, "", map[string]string{"Accept": "text/html"})
	assert.Equal(t, http.StatusNoContent, status)
	assert.Equal(t, healthText, headers.Get("Content-Type"))
	assert.Empty(t, body)

	status, headers, body = request(t, instance, http.MethodGet, path, "", map[string]string{"Accept": "text/html"})
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Equal(t, healthHTML, string(body))

	for accept, contentType := range map[string]string{
		"*/*":                               healthText,
		"text/*":                            healthText,
		"application/*":                     "application/json",
		"text/html;q=0.5, application/json": "application/json",
		"application/json, text/html":       "text/html; charset=UTF-8",
		"*/*, text/plain;q=0":               "text/html; charset=UTF-8",
		"image/png":                         healthText,
		"application/json;level=1":          healthText,
		"application/json, broken":          healthText,
		"application/json;q=2":              healthText,
		"application/json;q=0.9;extension=ignored": "application/json",
	} {
		status, headers, _ := request(t, instance, http.MethodGet, path, "", map[string]string{"Accept": accept})

		assert.Equal(t, http.StatusOK, status, accept)
		assert.Equal(t, contentType, headers.Get("Content-Type"), accept)
	}
}

func TestHealthcheckMountBoundariesWire(t *testing.T) {
	instance := startServer(t, "")

	for _, path := range []string{"/compute/healthcheck", "/compute/v2.1/healthcheck", "/healthcheck"} {
		status, _, body := request(t, instance, http.MethodGet, path, "", nil)
		assert.NotEqual(t, http.StatusOK, status, "%s %s", path, body)
	}
	for _, path := range []string{"/network/healthcheck.json", "/volume/healthchecks"} {
		status, _, body := request(t, instance, http.MethodGet, path, "", nil)
		assert.NotEqual(t, http.StatusOK, status, "%s %s", path, body)
	}
}
