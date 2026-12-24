package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityOAuth1SignedRequestsAndAccessTokenWire(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	consumer, err := oauth1.CreateConsumer(t.Context(), client, oauth1.CreateConsumerOpts{Description: "wire delegation"}).Extract()
	require.NoError(t, err)
	const requestPath = "/OS-OAUTH1/request_token"
	requestURL := instance.URL + identityPath + requestPath
	signed := func(project string) map[string]string {
		t.Helper()
		headers, err := (oauth1.RequestTokenOpts{OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
			OAuthSignatureMethod: oauth1.HMACSHA1, RequestedProjectID: project}).ToOAuth1RequestTokenHeaders(http.MethodPost, requestURL)
		require.NoError(t, err)
		return headers
	}
	missingConsumer := signed(bootstrapProjectID)
	missingConsumer["Authorization"] = strings.Replace(missingConsumer["Authorization"],
		`oauth_consumer_key="`+consumer.ID+`", `, "", 1)
	require.NotContains(t, missingConsumer["Authorization"], "oauth_consumer_key")
	for _, test := range []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{"missing Authorization header", map[string]string{}, http.StatusInternalServerError},
		{"missing OAuth consumer", missingConsumer, http.StatusBadRequest},
		{"missing requested project", signed(""), http.StatusBadRequest},
		{"unknown requested project", signed("missing-project"), http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, identityPath+requestPath, "", test.headers)
			assert.Equal(t, test.status, status, "%s", body)
		})
	}
	tampered := signed(bootstrapProjectID)
	tampered["Authorization"] = strings.Replace(tampered["Authorization"], `oauth_signature="`, `oauth_signature="tampered`, 1)
	status, failedHeaders, body := request(t, instance, http.MethodPost, identityPath+requestPath, "", tampered)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	// Unauthorized's supplied signature diagnostic is suppressed by the
	// pinned SecurityError formatter at its default insecure_debug=False.
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The request you have made requires authentication."}}`, string(body))
	assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, failedHeaders.Get("WWW-Authenticate"))
	headers := signed(bootstrapProjectID)
	headers["X-Auth-Token"] = "invalid-unrelated-identity-token"
	status, responseHeaders, body := request(t, instance, http.MethodPost, identityPath+requestPath, "", headers)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Equal(t, oauth1.OAuth1TokenContentType, responseHeaders.Get("Content-Type"))
	form, err := url.ParseQuery(string(body))
	require.NoError(t, err)
	require.Len(t, form, 3)
	require.Regexp(t, keystoneID, form.Get("oauth_token"))
	require.Regexp(t, keystoneID, form.Get("oauth_token_secret"))
	require.NotEmpty(t, form.Get("oauth_expires_at"))
	requested := &oauth1.Token{OAuthToken: form.Get("oauth_token"), OAuthTokenSecret: form.Get("oauth_token_secret")}
	authorizer := client.TokenID
	authorizePath := "/OS-OAUTH1/authorize/" + requested.OAuthToken
	member := authenticate(t, instance).Token()
	status, body = keystoneRequest(t, instance, member, http.MethodPut, "/OS-OAUTH1/authorize/missing", `{"roles":[{}]}`)
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	status, body = keystoneRequest(t, instance, authorizer, http.MethodPut, "/OS-OAUTH1/authorize/missing", `{"roles":[{}]}`)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = keystoneRequest(t, instance, authorizer, http.MethodPut, authorizePath, `{"roles":[{"id":"missing-role"}]}`)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The request you have made requires authentication."}}`, string(body))
	status, body = keystoneRequest(t, instance, authorizer, http.MethodPut, authorizePath,
		fmt.Sprintf(`{"roles":[{"id":%q}]}`, adminRoleID+"\n"))
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	authorized, err := oauth1.AuthorizeToken(t.Context(), client, requested.OAuthToken,
		oauth1.AuthorizeTokenOpts{Roles: []oauth1.Role{{ID: adminRoleID}}}).Extract()
	require.NoError(t, err)
	wrongVerifier := "ABCDEFGH"
	if wrongVerifier == authorized.OAuthVerifier {
		wrongVerifier = "JKLMNPQR"
	}
	badExchange := oauth1.CreateAccessTokenOpts{OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthToken: requested.OAuthToken, OAuthTokenSecret: requested.OAuthTokenSecret,
		OAuthSignatureMethod: oauth1.HMACSHA1, OAuthVerifier: wrongVerifier}
	_, err = oauth1.CreateAccessToken(t.Context(), client, badExchange).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	badExchangeHeaders, err := badExchange.ToOAuth1CreateAccessTokenHeaders(http.MethodPost,
		instance.URL+identityPath+"/OS-OAUTH1/access_token")
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPost, identityPath+"/OS-OAUTH1/access_token", "", badExchangeHeaders)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The request you have made requires authentication."}}`, string(body))
	access := exchangeOAuth1Token(t, client, consumer, requested, authorized.OAuthVerifier, oauth1.HMACSHA1)
	badExchange.OAuthVerifier = authorized.OAuthVerifier
	_, err = oauth1.CreateAccessToken(t.Context(), client, badExchange).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	accessPath := "/users/" + bootstrapAdminUserID + "/OS-OAUTH1/access_tokens/" + access.OAuthToken
	status, body = keystoneRequest(t, instance, authorizer, http.MethodGet, accessPath, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	expected := fmt.Sprintf(`{"access_token":{"id":%q,"consumer_id":%q,"project_id":%q,"authorizing_user_id":%q,"expires_at":%q,"links":{"self":%q,"roles":%q}}}`,
		access.OAuthToken, consumer.ID, bootstrapProjectID, bootstrapAdminUserID, access.OAuthExpiresAt.Format("2006-01-02T15:04:05.000000Z"),
		instance.URL+identityPath+accessPath, instance.URL+identityPath+accessPath+"/roles")
	// Compare the expiry as an instant independently of native fractional precision.
	var actual, want map[string]any
	require.NoError(t, json.Unmarshal(body, &actual))
	require.NoError(t, json.Unmarshal([]byte(expected), &want))
	actualRecord := actual["access_token"].(map[string]any)
	expiry, ok := actualRecord["expires_at"].(string)
	require.True(t, ok)
	parsedExpiry, err := time.Parse(time.RFC3339Nano, expiry)
	require.NoError(t, err)
	assert.True(t, access.OAuthExpiresAt.Equal(parsedExpiry))
	delete(actualRecord, "expires_at")
	delete(want["access_token"].(map[string]any), "expires_at")
	assert.Equal(t, want, actual)
	assert.NotContains(t, string(body), access.OAuthTokenSecret)
	for _, path := range []string{accessPath, accessPath + "/roles", accessPath + "/roles/" + adminRoleID} {
		status, body := keystoneRequest(t, instance, authorizer, http.MethodHead, path, "")
		assert.Equal(t, http.StatusOK, status, "%s", body)
		assert.Empty(t, body)
	}
	status, body = keystoneRequest(t, instance, authorizer, http.MethodGet, accessPath+"/roles/"+adminRoleID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var projectedRole struct {
		Role map[string]any `json:"role"`
	}
	require.NoError(t, json.Unmarshal(body, &projectedRole))
	assert.Equal(t, adminRoleID, projectedRole.Role["id"])
	assert.Equal(t, "admin", projectedRole.Role["name"])
	assert.NotContains(t, projectedRole.Role, "description")
	assert.NotContains(t, projectedRole.Role, "enabled")
	wrongUserPath := strings.Replace(accessPath, bootstrapAdminUserID, "wrong-user", 1)
	for _, test := range []struct {
		method, suffix string
		status         int
	}{
		{http.MethodGet, "", http.StatusNotFound}, {http.MethodGet, "/roles", http.StatusNotFound},
		{http.MethodGet, "/roles/" + adminRoleID, http.StatusUnauthorized}, {http.MethodDelete, "", http.StatusUnauthorized},
	} {
		status, body := keystoneRequest(t, instance, authorizer, test.method, wrongUserPath+test.suffix, "")
		assert.Equal(t, test.status, status, "%s", body)
		if test.status == http.StatusUnauthorized {
			assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The request you have made requires authentication."}}`, string(body))
		}
	}
	auth := oauth1.Create(t.Context(), client, oauth1.AuthOptions{OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthToken: access.OAuthToken, OAuthTokenSecret: access.OAuthTokenSecret, OAuthSignatureMethod: oauth1.HMACSHA1})
	identityToken, err := auth.ExtractToken()
	require.NoError(t, err)
	var identityProjection struct {
		OAuth1  map[string]any `json:"OS-OAUTH1"`
		Methods []string       `json:"methods"`
	}
	require.NoError(t, auth.ExtractInto(&identityProjection))
	assert.Equal(t, map[string]any{"access_token_id": access.OAuthToken, "consumer_id": consumer.ID},
		identityProjection.OAuth1)
	assert.Equal(t, []string{"oauth1"}, identityProjection.Methods)
	for _, path := range []string{accessPath, "/users/" + bootstrapAdminUserID + "/OS-OAUTH1/access_tokens"} {
		status, body := keystoneRequest(t, instance, identityToken.ID, http.MethodGet, path, "")
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform the requested action."}}`, string(body))
	}
	status, body = keystoneRequest(t, instance, identityToken.ID, http.MethodDelete, accessPath, "")
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform the requested action."}}`, string(body))
	status, body = keystoneRequest(t, instance, identityToken.ID, http.MethodPut,
		"/OS-OAUTH1/authorize/missing", `{"roles":[{"id":"`+adminRoleID+`"}]}`)
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform the requested action."}}`, string(body))
	assertOAuth1TokenManagesNoDelegation(t, instance, authorizer, identityToken.ID)
	for _, path := range []string{accessPath + "/roles", accessPath + "/roles/" + adminRoleID} {
		status, body = keystoneRequest(t, instance, identityToken.ID, http.MethodGet, path, "")
		assert.Equal(t, http.StatusOK, status, "%s", body)
	}
	status, body = keystoneRequest(t, instance, authorizer, http.MethodDelete, accessPath, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, body = keystoneRequest(t, instance, authorizer, http.MethodGet, accessPath, "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func assertOAuth1TokenManagesNoDelegation(t *testing.T, instance *httptest.Server, owner, delegated string) {
	t.Helper()
	trustBody := fmt.Sprintf(`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"project_id":%q,`+
		`"impersonation":false,"roles":[{"id":%q}]}}`,
		bootstrapAdminUserID, bootstrapAdminUserID, bootstrapProjectID, adminRoleID)
	status, body := keystoneRequest(t, instance, owner, http.MethodPost, "/OS-TRUST/trusts", trustBody)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var trust struct {
		Trust struct {
			ID string `json:"id"`
		} `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(body, &trust))
	ec2Path := "/users/" + bootstrapAdminUserID + "/credentials/OS-EC2"
	status, body = keystoneRequest(t, instance, owner, http.MethodPost, ec2Path, `{"tenant_id":"`+bootstrapProjectID+`"}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var ec2 struct {
		Credential struct {
			Access string `json:"access"`
		} `json:"credential"`
	}
	require.NoError(t, json.Unmarshal(body, &ec2))
	trustPath, credentialPath := "/OS-TRUST/trusts/"+trust.Trust.ID, ec2Path+"/"+ec2.Credential.Access

	for _, refused := range []struct{ method, path, body string }{
		{http.MethodPost, "/OS-TRUST/trusts", trustBody},
		{http.MethodGet, "/OS-TRUST/trusts", ""},
		{http.MethodGet, trustPath, ""},
		{http.MethodDelete, trustPath, ""},
		{http.MethodPost, "/credentials", fmt.Sprintf(
			`{"credential":{"type":"ec2","user_id":%q,"project_id":%q,"blob":"{\"access\":\"a\",\"secret\":\"s\"}"}}`,
			bootstrapAdminUserID, bootstrapProjectID)},
		{http.MethodGet, credentialPath, ""},
		{http.MethodDelete, credentialPath, ""},
	} {
		status, body = keystoneRequest(t, instance, delegated, refused.method, refused.path, refused.body)
		assert.Equal(t, http.StatusForbidden, status, "%s %s: %s", refused.method, refused.path, body)
	}
	for _, path := range []string{trustPath, credentialPath} {
		status, body = keystoneRequest(t, instance, owner, http.MethodGet, path, "")
		assert.Equal(t, http.StatusOK, status, "%s", body)
	}
}
