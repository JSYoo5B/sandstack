package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Barbican decodes the bytes of the body, where Python skips everything
// outside the base64 alphabet.
//
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/functionaltests/api/v1/functional/test_secrets.py
func TestSecretPutSkipsBytesOutsideBase64Wire(t *testing.T) {
	k := newKeyManagerWire(t)
	binary := map[string]string{"Content-Type": "application/octet-stream", "Content-Encoding": "base64"}

	for sent, want := range map[string]string{
		"\xb0": "", "\U0001F37A": "", "bWFk\xb0ZQ==": "made",
	} {
		secret := k.create(t, "/secrets", `{"name":"example"}`)

		k.send(t, http.MethodPut, secret, sent, http.StatusNoContent, binary)
		_, stored := k.send(t, http.MethodGet, secret+"/payload", "", http.StatusOK)

		assert.Equal(t, want, string(stored), "%q", sent)
	}
	unpadded := k.create(t, "/secrets", `{"name":"example"}`)

	k.send(t, http.MethodPut, unpadded, "bWFk\xb0ZQ", http.StatusInternalServerError, binary)
}
