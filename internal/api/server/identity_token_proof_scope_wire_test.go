package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenProofIssuesDomainAndSystemScopeWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, "scoped-user", "default")
	for _, target := range []string{"/domains/default/users/", "/system/users/"} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPut,
			target+user+"/roles/"+memberRoleID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}}}}`,
		user, grantUserPassword), nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for field, scope := range map[string]string{
		"domain": `{"domain":{"id":"default"}}`,
		"system": `{"system":{"all":true}}`,
	} {
		t.Run(field, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
				`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},"scope":%s}}`,
				headers.Get("X-Subject-Token"), scope), nil)

			require.Equal(t, http.StatusCreated, status, "%s", body)
			var issued struct {
				Token map[string]json.RawMessage `json:"token"`
			}
			require.NoError(t, json.Unmarshal(body, &issued))
			assert.Contains(t, issued.Token, field)
			assert.NotContains(t, issued.Token, "project")
		})
	}
}
