package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/token/token_formatters.py#L78-L92
func TestKeystoneUnroutedAnswers(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	headers := map[string]string{"X-Auth-Token": token}

	t.Run("unknown URL", func(t *testing.T) {
		for _, path := range []string{"/bogus", "/role_assignments/zz"} {
			status, response, body := request(t, instance, http.MethodGet, identityPath+path, "", headers)

			assert.Equal(t, http.StatusNotFound, status)
			assert.Equal(t, "text/html; charset=utf-8", response.Get("Content-Type"))
			assert.Equal(t, "<!doctype html>\n<html lang=en>\n<title>404 Not Found</title>\n<h1>Not Found</h1>\n"+
				"<p>The requested URL was not found on the server. If you entered the URL manually please check "+
				"your spelling and try again.</p>\n", string(body))
		}
	})

	t.Run("refused method", func(t *testing.T) {
		for _, tc := range []struct{ method, path, allow string }{
			{http.MethodPost, "/role_assignments", "GET, HEAD, OPTIONS"},
			{http.MethodPatch, "/users", "GET, HEAD, POST, OPTIONS"},
			{http.MethodPut, "/auth/tokens", "GET, HEAD, POST, DELETE, OPTIONS"},
		} {
			status, response, body := request(t, instance, tc.method, identityPath+tc.path, "{}", headers)

			assert.Equal(t, http.StatusMethodNotAllowed, status, "%s %s", tc.method, tc.path)
			assert.Equal(t, tc.allow, response.Get("Allow"))
			assert.Equal(t, "application/json", response.Get("Content-Type"))
			assert.Equal(t, `{"message": "The method is not allowed for the requested URL."}`+"\n", string(body))
		}
	})

	t.Run("options", func(t *testing.T) {
		status, response, body := request(t, instance, http.MethodOptions, identityPath+"/users", "", nil)

		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, "GET, HEAD, POST, OPTIONS", response.Get("Allow"))
		assert.Equal(t, "text/html; charset=utf-8", response.Get("Content-Type"))
		assert.Empty(t, body)
	})

	t.Run("spent token", func(t *testing.T) {
		spent := authenticate(t, instance).Token()
		subject := map[string]string{"X-Auth-Token": token, "X-Subject-Token": spent}
		status, _, body := request(t, instance, http.MethodDelete, tokensPath, "", subject)
		assert.Equal(t, http.StatusNoContent, status, "%s", body)

		status, _, body = request(t, instance, http.MethodGet, tokensPath, "", subject)

		assert.Equal(t, http.StatusNotFound, status)
		assert.Contains(t, string(body), "Failed to validate token")
	})
}
