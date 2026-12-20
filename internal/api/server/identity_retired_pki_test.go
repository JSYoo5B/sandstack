package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityRetiredPKIRoutes(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	gone := "This API is no longer available due to the removal of support for PKI tokens."
	for _, tc := range []struct {
		path    string
		status  int
		message string
	}{
		{identityPath + "/auth/tokens/OS-PKI/revoked", http.StatusForbidden,
			"You are not authorized to perform the requested action."},
		{identityPath + "/OS-SIMPLE-CERT/ca", http.StatusGone, gone},
		{identityPath + "/OS-SIMPLE-CERT/certificates", http.StatusGone, gone},
	} {
		for _, headers := range []map[string]string{nil, {"X-Auth-Token": admin.TokenID}} {
			t.Run(tc.path, func(t *testing.T) {
				status, responseHeaders, body := request(t, instance, http.MethodGet, tc.path, "", headers)
				headStatus, _, headBody := request(t, instance, http.MethodHead, tc.path, "", headers)

				require.Equal(t, tc.status, status, "%s", body)
				requireJSON(t, responseHeaders)
				var response map[string]map[string]any
				require.NoError(t, json.Unmarshal(body, &response))
				assert.Equal(t, map[string]map[string]any{"error": {
					"code": float64(tc.status), "title": http.StatusText(tc.status), "message": tc.message,
				}}, response)
				assert.Empty(t, responseHeaders.Get("WWW-Authenticate"))
				assert.Equal(t, tc.status, headStatus)
				assert.Empty(t, headBody)
			})
		}
	}
}
