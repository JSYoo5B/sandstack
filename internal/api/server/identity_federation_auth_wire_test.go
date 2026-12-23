package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const samlPath = "/identity/v3/auth/OS-FEDERATION/saml2"

func TestIdentitySAMLAssertionRefusals(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	headers := map[string]string{"X-Auth-Token": token, "Content-Type": "application/json"}
	admin := map[string]string{"X-Auth-Token": domainAdminClient(t, instance, false).TokenID}
	for id, enabled := range map[string]string{"partner": "true", "dormant": "false"} {
		status, _, body := request(t, instance, http.MethodPut,
			"/identity/v3/OS-FEDERATION/service_providers/"+id,
			`{"service_provider":{"auth_url":"https://sp.example.com/auth",`+
				`"sp_url":"https://sp.example.com/sp","enabled":`+enabled+`}}`, admin)
		require.Equal(t, http.StatusCreated, status, string(body))
	}

	exchange := func(tokenID, providerID string) string {
		return `{"auth":{"identity":{"token":{"id":"` + tokenID + `"}},` +
			`"scope":{"service_provider":{"id":"` + providerID + `"}}}}`
	}
	for name, test := range map[string]struct {
		body    string
		status  int
		message string
	}{
		"missing provider": {exchange(token, "absent"), http.StatusNotFound,
			"Could not find Service Provider: absent."},
		"disabled provider": {exchange(token, "dormant"), http.StatusForbidden,
			"You are not authorized to perform the requested action."},
		"unknown token": {exchange("absent", "partner"), http.StatusNotFound,
			"Could not recognize Fernet token"},
		"unsignable": {exchange(token, "partner"), http.StatusInternalServerError,
			"An unexpected error prevented the server from fulfilling your request."},
	} {
		for _, path := range []string{samlPath, samlPath + "/ecp"} {
			t.Run(name, func(t *testing.T) {
				status, _, body := request(t, instance, http.MethodPost, path, test.body, headers)

				assert.Equal(t, test.status, status)
				assert.Contains(t, string(body), test.message)
			})
		}
	}

	status, response, _ := request(t, instance, http.MethodGet, samlPath, "", headers)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
	assert.Equal(t, "POST, OPTIONS", response.Get("Allow"))

	status, _, body := request(t, instance, http.MethodPost, samlPath, `{"auth":{}}`, headers)
	assert.Equal(t, http.StatusBadRequest, status, string(body))
}

func TestIdentityWebSSOWithoutFederationProxy(t *testing.T) {
	instance := startServer(t, "")
	auth := "/identity/v3/auth/OS-FEDERATION"
	provider := auth + "/identity_providers/acme/protocols/mapped/websso"

	for path, expected := range map[string]int{
		auth + "/websso/mapped": http.StatusUnauthorized,
		provider:                http.StatusBadRequest,
		provider + "?origin=https%3A%2F%2Fdash.example.com": http.StatusUnauthorized,
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			status, _, _ := request(t, instance, method, path, "", map[string]string{"REMOTE_USER": "admin"})

			assert.Equal(t, expected, status, method+" "+path)
		}
	}
}
