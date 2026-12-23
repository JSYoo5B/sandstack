package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py#L836-L884
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini
func TestAuthTokenRefusesUnconfirmedTokens(t *testing.T) {
	instance := startServer(t, "")

	for name, path := range map[string]string{
		"compute":       computePath + "/b61cd510a075482f8b00e527107a6496/servers",
		"network":       networksPath,
		"block storage": "/volume/v3/b61cd510a075482f8b00e527107a6496/volumes",
	} {
		for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
			t.Run(name, func(t *testing.T) {
				status, response, body := request(t, instance, http.MethodGet, path, "", headers)

				assert.Equal(t, http.StatusUnauthorized, status)
				assert.Equal(t, `Keystone uri="`+instance.URL+`/identity"`, response.Get("WWW-Authenticate"))
				assert.Equal(t, "application/json", response.Get("Content-Type"))
				assert.NotEmpty(t, response.Get("X-Openstack-Request-Id"))
				assert.Equal(t, `{"error": {"code": 401, "title": "Unauthorized", `+
					`"message": "The request you have made requires authentication."}}`, string(body))
			})
		}
	}
}

func TestAuthTokenRefusesRepeatedTokenHeaders(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for name, path := range map[string]string{
		"compute":       computePath + "/servers",
		"network":       networksPath,
		"image":         "/image/v2/images",
		"block storage": "/volume/v3/volumes",
		"identity":      "/identity/v3/users",
	} {
		t.Run(name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, instance.URL+path, nil)
			require.NoError(t, err)
			request.Header["X-Auth-Token"] = []string{token, token}

			response, err := instance.Client().Do(request)
			require.NoError(t, err)
			defer response.Body.Close()

			assert.Equal(t, http.StatusUnauthorized, response.StatusCode)
		})
	}
}
