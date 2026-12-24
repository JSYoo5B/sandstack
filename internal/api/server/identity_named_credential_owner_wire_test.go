package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keystone takes the project from the user ID's credential, then checks the
// secret of the credential that the named user has.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/core.py#L228-L262
func TestNamedApplicationCredentialUsesTheNamedUser(t *testing.T) {
	const unauthorized = "The request you have made requires authentication."
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner := tokenUserID(t, provider)
	admin := domainAdminClient(t, instance, false).TokenID
	create := func(token, userID, secret string) {
		t.Helper()
		status, data := keystoneRequest(t, instance, token, http.MethodPost,
			"/users/"+userID+"/application_credentials",
			`{"application_credential":{"name":"shared","secret":"`+secret+`"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	body := func(name, secret string) string {
		return fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],"application_credential":`+
			`{"name":"shared","secret":%q,"user":{"id":%q,"name":%q,"domain":{"id":"default"}}}}}}`, secret, owner, name)
	}
	create(provider.Token(), owner, "owner-secret")

	assertAuthError(t, instance, body("nobody", "owner-secret"), http.StatusUnauthorized, unauthorized)
	assertAuthError(t, instance, body("admin", "owner-secret"), http.StatusInternalServerError,
		"An unexpected error prevented the server from fulfilling your request.")
	create(admin, bootstrapAdminUserID, "admin-secret")
	assertAuthError(t, instance, body("admin", "owner-secret"), http.StatusUnauthorized, unauthorized)
	issueToken(t, instance, body(username, "owner-secret"))
}
