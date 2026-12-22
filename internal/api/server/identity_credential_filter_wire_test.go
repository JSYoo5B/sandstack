package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneCredentialInexactListFiltersOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	var subject struct {
		Token struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &subject))
	owner := "/users/" + subject.Token.User.ID
	for path, body := range map[string]string{
		owner + "/application_credentials": `{"application_credential":{"name":"Deployer",` +
			`"access_rules":[{"service":"compute","path":"/v2.1/servers","method":"GET"}]}}`,
		"/credentials": `{"credential":{"type":"totp","blob":"seed",` +
			`"user_id":"` + subject.Token.User.ID + `"}}`,
	} {
		status, data := keystoneRequest(t, instance, token, http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}

	for path, want := range map[string]int{
		owner + "/application_credentials?name__istartswith=dep": 1,
		owner + "/application_credentials?name__startswith=dep":  0,
		owner + "/application_credentials?name__contains=ploy":   1,
		owner + "/access_rules?path__icontains=SERVERS":          1,
		owner + "/access_rules?service__startswith=comp":         1,
		owner + "/access_rules?method__contains=OS":              0,
		"/credentials?type__iendswith=OTP":                       1,
		"/credentials?type__contains=OTP":                        0,
	} {
		status, data := keystoneRequest(t, instance, token, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s: %s", path, data)
		var listed struct {
			ApplicationCredentials []any `json:"application_credentials"`
			AccessRules            []any `json:"access_rules"`
			Credentials            []any `json:"credentials"`
		}
		require.NoError(t, json.Unmarshal(data, &listed))
		got := len(listed.ApplicationCredentials) + len(listed.AccessRules) + len(listed.Credentials)
		assert.Equal(t, want, got, path)
	}
}
