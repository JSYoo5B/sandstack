package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L360-L364
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/auth.py#L419-L421
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_oauth1.py#L95-L101
func TestKeystonePostOnlyResourcesRefuseReads(t *testing.T) {
	instance := startServer(t, "")

	for _, path := range []string{
		"/users/unknown/password",
		"/auth/OS-FEDERATION/saml2",
		"/auth/OS-FEDERATION/saml2/ecp",
		"/OS-OAUTH1/request_token",
		"/OS-OAUTH1/access_token",
	} {
		t.Run(path, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				status, header, body := request(t, instance, method, identityPath+path, "", nil)

				assert.Equal(t, http.StatusMethodNotAllowed, status, method)
				assert.Equal(t, "POST", header.Get("Allow"), method)
				assert.Equal(t, "application/json", header.Get("Content-Type"), method)
				if method == http.MethodGet {
					assert.Equal(t, `{"message": "The method is not allowed for the requested URL."}`+"\n", string(body))
				} else {
					assert.Empty(t, body)
				}
			}

			status, header, _ := request(t, instance, http.MethodPut, identityPath+path, "{}", nil)

			assert.Equal(t, http.StatusMethodNotAllowed, status)
			assert.Equal(t, "GET, HEAD, POST, OPTIONS", header.Get("Allow"))
		})
	}
}
