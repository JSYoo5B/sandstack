package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 loads ec2credential
// only as a token method marker; its common authentication plugin always refuses.
func TestIdentityEC2CredentialMarkerRejectsCommonAuthentication(t *testing.T) {
	instance := startServer(t, "")
	for _, methods := range []string{
		`["ec2credential"]`, `["ec2credential","password"]`, `["password","ec2credential"]`,
	} {
		body := fmt.Sprintf(`{"auth":{"identity":{"methods":%s,"ec2credential":{},`+
			`"password":{"user":{"id":"missing-marker-user","password":"invalid"}}}}}`, methods)
		status, headers, response := request(t, instance, http.MethodPost, tokensPath, body, nil)

		require.Equal(t, http.StatusUnauthorized, status, "%s", response)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",`+
			`"message":"The request you have made requires authentication."}}`, string(response))
		assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
		assert.Empty(t, headers.Get("X-Subject-Token"))
		assert.Empty(t, headers.Get("Openstack-Auth-Receipt"))
	}
}
