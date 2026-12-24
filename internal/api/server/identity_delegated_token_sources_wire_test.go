package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/ec2tokens.py#L64-L78
func TestEC2TokenExchangeIgnoresNocatalog(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	credentials := ec2SignedCredentials(t, ec2ExchangeOptions(f.credential, "4", time.Now().UTC()))

	status, _, body := request(t, f.instance, http.MethodPost, ec2TokenExchangePath+"?nocatalog",
		ec2JSON(t, map[string]any{"credentials": credentials}), map[string]string{"X-Auth-Token": f.admin.TokenID})

	require.Equal(t, http.StatusOK, status, "%s", body)
	var issued struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	assert.NotEmpty(t, issued.Token["catalog"])
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L115-L132
func TestOAuth1AuthorizationReportsADeletedProject(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	project := createGrantProject(t, instance, client.TokenID, "short-lived", "default")
	consumer, err := oauth1.CreateConsumer(t.Context(), client, oauth1.CreateConsumerOpts{}).Extract()
	require.NoError(t, err)
	requested, err := oauth1.RequestToken(t.Context(), client, oauth1.RequestTokenOpts{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthSignatureMethod: oauth1.HMACSHA1, RequestedProjectID: project,
	}).Extract()
	require.NoError(t, err)
	status, body := keystoneRequest(t, instance, client.TokenID, http.MethodDelete, "/projects/"+project, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	for _, roles := range []string{`[]`, `[{"id":"` + adminRoleID + `"}]`} {
		status, body = keystoneRequest(t, instance, client.TokenID, http.MethodPut,
			"/OS-OAUTH1/authorize/"+requested.OAuthToken, `{"roles":`+roles+`}`)

		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		assert.Contains(t, string(body), "Could not find project: "+project+".")
	}
}

// Keystone resolves the credential by the user's ID, then the plugin reads the name first.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/core.py#L150-L177
func TestNamedApplicationCredentialUserWithIDAndNameNeedsADomain(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner := tokenUserID(t, provider)
	status, data := keystoneRequest(t, instance, provider.Token(), http.MethodPost,
		"/users/"+owner+"/application_credentials", `{"application_credential":{"name":"named","secret":"named-secret"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	body := func(credential, user string) string {
		return fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],"application_credential":`+
			`{"name":%q,"secret":"named-secret","user":%s}}}}`, credential, user)
	}
	expecting := func(attribute, target string) string {
		return "Expecting to find " + attribute + " in " + target + ". The server could not comply with the request " +
			"since it is either malformed or otherwise incorrect. The client is assumed to be in error."
	}
	both := fmt.Sprintf(`{"id":%q,"name":%q`, owner, username)

	assertAuthError(t, instance, body("named", both+`}`), http.StatusBadRequest, expecting("domain", "user"))
	assertAuthError(t, instance, body("named", both+`,"domain":{}}`), http.StatusBadRequest, expecting("id or name", "domain"))
	assertAuthError(t, instance, body("unknown", both+`}`), http.StatusUnauthorized,
		"The request you have made requires authentication.")
	issueToken(t, instance, body("named", both+`,"domain":{"id":"default"}}`))
	issueToken(t, instance, body("named", fmt.Sprintf(`{"id":%q}`, owner)))
}
