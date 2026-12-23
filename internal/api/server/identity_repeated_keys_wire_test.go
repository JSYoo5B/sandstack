package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityRepeatedKeysKeepLastValueWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)

	status, _, body := request(t, instance, http.MethodPost, identityPath+"/auth/tokens",
		`{"auth":{"identity":{"methods":["password"],"password":{`+
			`"user":{"id":"0123456789abcdef"},`+
			`"user":{"name":"`+username+`","domain":{"id":"default"},"password":"wrong","password":"`+password+`"}`+
			`}}}}`, nil)

	require.Equal(t, http.StatusCreated, status, "%s", body)

	status, _, body = request(t, instance, http.MethodPost,
		identityPath+"/users/"+tokenUserID(t, provider)+"/application_credentials",
		`{"application_credential":{"name":"first","description":"dropped"},`+
			`"application_credential":{"name":"last"}}`,
		map[string]string{"X-Auth-Token": provider.Token()})

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Credential struct {
			Name        string  `json:"name"`
			Description *string `json:"description"`
		} `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, "last", created.Credential.Name)
	assert.Nil(t, created.Credential.Description)
}
