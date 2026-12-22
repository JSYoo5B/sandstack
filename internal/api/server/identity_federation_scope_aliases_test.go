package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFederationScopeListAliases(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)

	for _, collection := range []string{"projects", "domains"} {
		status, expected := keystoneRequest(t, instance, admin.TokenID, http.MethodGet,
			"/auth/"+collection, "")
		require.Equal(t, http.StatusOK, status, "%s", expected)

		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodGet,
			"/OS-FEDERATION/"+collection, "")

		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, strings.Replace(string(expected), "/auth/"+collection,
			"/OS-FEDERATION/"+collection, 1), string(body))
		status, _ = keystoneRequest(t, instance, "", http.MethodGet, "/OS-FEDERATION/"+collection, "")
		assert.Equal(t, http.StatusUnauthorized, status)
	}
}
