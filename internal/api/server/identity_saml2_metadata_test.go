package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentitySAML2MetadataWithoutMetadataFile(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	path := identityPath + "/OS-FEDERATION/saml2/metadata"
	for name, headers := range map[string]map[string]string{
		"anonymous": nil,
		"admin":     {"X-Auth-Token": admin.TokenID},
	} {
		t.Run(name, func(t *testing.T) {
			status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)
			headStatus, _, headBody := request(t, instance, http.MethodHead, path, "", headers)

			require.Equal(t, http.StatusInternalServerError, status, "%s", body)
			requireJSON(t, responseHeaders)
			var response map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Equal(t, map[string]map[string]any{"error": {
				"code":    float64(http.StatusInternalServerError),
				"title":   "Internal Server Error",
				"message": "An unexpected error prevented the server from fulfilling your request.",
			}}, response)
			assert.Equal(t, http.StatusInternalServerError, headStatus)
			assert.Empty(t, headBody)
		})
	}
}
