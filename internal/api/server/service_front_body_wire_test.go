package server_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/sizelimit.py#L67-L113
func TestChunkedBodyLimitFollowsAuthentication(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	server := computePath + "/servers/00000000-0000-0000-0000-000000000000"
	send := func(path, token string) (int, string) {
		// Hiding the reader's type leaves the length undeclared.
		body := io.MultiReader(strings.NewReader(strings.Repeat(" ", 114689)))
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, instance.URL+path, body)
		require.NoError(t, err)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Auth-Token", token)
		response, err := instance.Client().Do(req)
		require.NoError(t, err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		require.NoError(t, err)

		return response.StatusCode, string(data)
	}
	expected := fmt.Sprintf(`{"message":%q,"code":"413 Request Entity Too Large",`+
		`"title":"Request Entity Too Large"}`, "Request is too large. Larger than 114688.<br /><br />\n\n\n")

	for _, path := range []string{
		server + "/action",
		volumePath + "/" + volumeProjectID(t, provider) + "/volumes",
	} {
		status, body := send(path, provider.Token())

		assert.Equal(t, http.StatusRequestEntityTooLarge, status, path)
		assert.JSONEq(t, expected, body, path)

		status, _ = send(path, "unknown-token")

		assert.Equal(t, http.StatusUnauthorized, status, path)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L513-L572
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L840-L901
func TestBodyChecksPrecedeTheURLProjectComparison(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	const (
		malformed   = "Malformed request body"
		unsupported = "Unsupported Content-Type"
		novaPath    = computePath + "/other/servers"
		cinderPath  = volumePath + "/other/volumes"
	)
	novaMismatch := "Malformed request URL: URL's project_id 'other' doesn't match Context's project_id '" +
		tokenProjectID(t, provider) + "'"

	for _, test := range []struct {
		name, method, path, body, mediaType string
		status                              int
		kind, message                       string
	}{
		{"nova media type", http.MethodPost, novaPath, `{}`, "application/xml", 415, "badMediaType", unsupported},
		{"nova body", http.MethodPost, novaPath, `{`, "application/json", 400, "badRequest", malformed},
		{"nova plain text", http.MethodPost, novaPath, `{}`, "text/plain", 400, "badRequest", novaMismatch},
		{"nova deletion body", http.MethodDelete, novaPath + "/id", `{`, "application/json", 400, "badRequest", novaMismatch},
		{"nova action keys", http.MethodPost, novaPath + "/id/action", `{}`, "application/json", 400, "badRequest", malformed},
		{"nova action", http.MethodPost, novaPath + "/id/action", `{"os-stop":null}`, "application/json",
			400, "badRequest", novaMismatch},
		{"cinder media type", http.MethodPost, cinderPath, `{}`, "text/plain", 415, "badMediaType", unsupported},
		{"cinder body", http.MethodPost, cinderPath, `{`, "application/json", 400, "badRequest", malformed},
		{"cinder deletion body", http.MethodDelete, cinderPath + "/id", `{`, "application/json", 400, "badRequest", malformed},
		{"cinder action keys", http.MethodPost, cinderPath + "/id/action", `{}`, "application/json", 400, "badRequest", malformed},
		{"cinder empty action", http.MethodPost, cinderPath + "/id/action", "", "application/json", 400, "badRequest",
			"There is no such action: None. Verify the request body and Content-Type header and try again."},
		{"cinder valid body", http.MethodPost, cinderPath, `{}`, "application/json", 400, "badRequest", "Malformed request url"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, test.body, map[string]string{
				"X-Auth-Token": provider.Token(),
				"Content-Type": test.mediaType,
			})

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, fmt.Sprintf(`{%q:{"code":%d,"message":%q}}`, test.kind, test.status, test.message), string(body))
		})
	}
}

// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/http_proxy_to_wsgi.py
func TestForwardedHeadersDoNotChangeLinks(t *testing.T) {
	instance := startServer(t, "")

	for _, path := range []string{"/compute/", "/volume/", "/network/", "/identity/"} {
		_, _, plain := request(t, instance, http.MethodGet, path, "", nil)
		_, headers, forwarded := request(t, instance, http.MethodGet, path, "", map[string]string{
			"Forwarded":          "proto=https;host=proxy.example",
			"X-Forwarded-Proto":  "https",
			"X-Forwarded-Host":   "proxy.example",
			"X-Forwarded-Prefix": "/prefix",
			"Origin":             "https://dashboard.example",
		})

		assert.Contains(t, string(plain), instance.URL, path)
		assert.Equal(t, string(plain), string(forwarded), path)
		assert.Empty(t, headers.Get("Access-Control-Allow-Origin"), path)
	}
}
