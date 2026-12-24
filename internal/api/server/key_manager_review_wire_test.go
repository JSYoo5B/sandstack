package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Python's json.loads refuses bytes that are not UTF-8.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/__init__.py#L52-L61
func TestKeyManagerRefusesABodyThatIsNotUTF8(t *testing.T) {
	k := newKeyManagerWire(t)

	k.refuse(t, http.MethodPost, "/secrets", "{\"payload\":\"made\xffup\",\"payload_content_type\":\"text/plain\"}",
		http.StatusBadRequest, "Malformed JSON")

	assert.Equal(t, float64(0), k.read(t, "/secrets")["total"])
}

// The cors filter comes before auth_token in Barbican's pipelines.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/etc/barbican/barbican-api-paste.ini#L7-L17
// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/cors.py#L264-L299
func TestKeyManagerAnswersPreflightWithoutAuthentication(t *testing.T) {
	enabled := startKeyManager(t, time.Now)
	disabled := startServer(t, "")

	for _, path := range []string{"/key-manager/", keyManagerPath + "/secrets"} {
		status, _, body := request(t, enabled, http.MethodOptions, path, "", nil)
		assert.Equal(t, http.StatusOK, status, path)
		assert.Empty(t, body, path)

		status, _, _ = request(t, disabled, http.MethodOptions, path, "", nil)
		assert.Equal(t, http.StatusNotFound, status, path)

		status, _, _ = request(t, disabled, http.MethodGet, path, "", nil)
		assert.Equal(t, http.StatusNotFound, status, path)
	}
}

// The admin role covers a secret's description in every project, but not its payload.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/policies/secrets.py
func TestKeyManagerAdminOfAnotherProjectCannotReadAPayload(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	admin := k.as(issueAdminToken(t, k.instance, "").ID)

	assert.Equal(t, "example", admin.read(t, secret)["name"])
	admin.refuse(t, http.MethodGet, secret+"/payload", "", http.StatusForbidden,
		"Secret payload retrieval attempt not allowed - please review your user/project privileges")
	admin.refuse(t, http.MethodGet, secret, "", http.StatusForbidden,
		"Secret retrieval attempt not allowed - please review your user/project privileges",
		map[string]string{"Accept": "text/plain"})
	admin.send(t, http.MethodDelete, secret, "", http.StatusNoContent)
}
