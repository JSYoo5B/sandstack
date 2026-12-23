package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneTrustExplicitNullRedelegationCountOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	var subject struct {
		Token struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
			Project struct {
				ID string `json:"id"`
			} `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &subject))
	user := subject.Token.User.ID

	status, data := keystoneRequest(t, instance, token, http.MethodPost, "/OS-TRUST/trusts",
		`{"trust":{"trustor_user_id":"`+user+`","trustee_user_id":"`+user+`","project_id":"`+
			subject.Token.Project.ID+`","impersonation":false,"allow_redelegation":true,`+
			`"redelegation_count":null,"roles":[{"name":"member"}]}}`)

	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Trust map[string]any `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Contains(t, created.Trust, "redelegation_count")
	assert.Nil(t, created.Trust["redelegation_count"])
}
