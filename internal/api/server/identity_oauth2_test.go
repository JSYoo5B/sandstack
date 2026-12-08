package server_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const oauth2TokenPath = identityPath + "/OS-OAUTH2/token"

func TestIdentityOAuth2Options(t *testing.T) {
	instance := startServer(t, "")
	status, headers, body := request(t, instance, http.MethodOptions, oauth2TokenPath, "", nil)
	require.Equal(t, http.StatusOK, status)
	assert.Empty(t, body)
	methods := strings.Split(strings.ReplaceAll(headers.Get("Allow"), " ", ""), ",")
	assert.ElementsMatch(t, []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, methods)
}

func oauth2Form(credential *applicationcredentials.ApplicationCredential) url.Values {
	return url.Values{"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {credential.Secret}}
}

func requireOAuth2Success(t *testing.T, status int, headers http.Header, body []byte) string {
	t.Helper()
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	assert.Len(t, fields, 3)
	var result struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	require.NotEmpty(t, result.AccessToken)
	assert.Equal(t, "Bearer", result.TokenType)
	assert.Equal(t, 3600, result.ExpiresIn)
	return result.AccessToken
}

func assertOAuth2Error(t *testing.T, instance *httptest.Server, status int, headers http.Header, body []byte, wantStatus int, title, description string) {
	t.Helper()
	require.Equal(t, wantStatus, status, "%s", body)
	requireJSON(t, headers)
	expected, err := json.Marshal(map[string]string{"error": title, "error_description": description})
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(body))
	if status == http.StatusUnauthorized {
		assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
	} else {
		assert.Empty(t, headers.Get("WWW-Authenticate"))
	}
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 api/os_oauth2.py73–188
// authenticates existing application credentials and advertises configured TTL.
func TestIdentityOAuth2ClientCredentialsIssueIdentityTokens(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	userID := tokenUserID(t, provider)
	expiresAt := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Second)
	credential, err := applicationcredentials.Create(t.Context(), identity, userID, applicationcredentials.CreateOpts{
		Name: "oauth2-client", Secret: "literal%2F+secret:密碼", Roles: []applicationcredentials.Role{{Name: "reader"}}, ExpiresAt: &expiresAt,
	}).Extract()
	require.NoError(t, err)
	form := oauth2Form(credential)
	form.Set("scope", "system")
	form.Set("project_id", "not-the-credential-project")
	status, headers, body := request(t, instance, http.MethodPost, oauth2TokenPath, form.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Auth-Token": "irrelevant-invalid-token"})
	bearer := requireOAuth2Success(t, status, headers, body)
	normal, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, ApplicationCredentialID: credential.ID, ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)
	normalResult, ok := normal.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	var normalResponse struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, normalResult.Result.ExtractInto(&normalResponse))
	getResult := tokens.Get(t.Context(), identity, bearer)
	require.NoError(t, getResult.Err)
	var oauthResponse struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, getResult.Result.ExtractInto(&oauthResponse))
	for _, field := range []string{"user", "project", "roles", "methods", "application_credential", "catalog", "is_domain"} {
		assert.Equal(t, normalResponse.Token[field], oauthResponse.Token[field], "field %s", field)
	}
	assert.Equal(t, []any{"application_credential"}, oauthResponse.Token["methods"])
	assert.NotContains(t, oauthResponse.Token, "system")
	assert.Equal(t, credential.ProjectID, oauthResponse.Token["project"].(map[string]any)["id"])
	assert.Equal(t, userID, oauthResponse.Token["user"].(map[string]any)["id"])
	actualToken, err := getResult.ExtractToken()
	require.NoError(t, err)
	assert.Equal(t, expiresAt, actualToken.ExpiresAt)
	assert.Less(t, time.Until(actualToken.ExpiresAt), time.Hour)
	expectedUser, err := users.Get(t.Context(), identity, userID).Extract()
	require.NoError(t, err)
	bearerClient := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{TokenID: bearer}, Endpoint: identity.Endpoint}
	actualUser, err := users.Get(t.Context(), bearerClient, userID).Extract()
	require.NoError(t, err)
	assert.Equal(t, expectedUser, actualUser)
	_, err = applicationcredentials.Create(t.Context(), bearerClient, userID, applicationcredentials.CreateOpts{Name: "restricted-child"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	require.NoError(t, tokens.Revoke(t.Context(), identity, bearer).Err)
	_, err = users.Get(t.Context(), bearerClient, userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	// Token revocation leaves the stored client credential reusable.
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	nextBearer := requireOAuth2Success(t, status, headers, body)
	assert.NotEqual(t, bearer, nextBearer)
	require.NoError(t, applicationcredentials.Delete(t.Context(), identity, userID, credential.ID).ExtractErr())
	bearerClient.ProviderClient.SetToken(nextBearer)
	_, err = users.Get(t.Context(), bearerClient, userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	assertOAuth2Error(t, instance, status, headers, body, http.StatusNotFound, "other_error",
		"An unknown error occurred and failed to get an OAuth2.0 access token.")
	resetCredential, err := applicationcredentials.Create(t.Context(), identity, userID,
		applicationcredentials.CreateOpts{Name: "oauth2-reset-client", Secret: "reset-secret"}).Extract()
	require.NoError(t, err)
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(resetCredential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	bearerClient.ProviderClient.SetToken(requireOAuth2Success(t, status, headers, body))
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = users.Get(t.Context(), bearerClient, userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(resetCredential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	assertOAuth2Error(t, instance, status, headers, body, http.StatusNotFound, "other_error",
		"An unknown error occurred and failed to get an OAuth2.0 access token.")
}

func TestIdentityOAuth2FormBasicPrecedenceAndFlatErrors(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	credential, err := applicationcredentials.Create(t.Context(), identity, tokenUserID(t, provider), applicationcredentials.CreateOpts{
		Name: "oauth2-parsing", Secret: "literal%2F+secret:密碼",
	}).Extract()
	require.NoError(t, err)
	basic := func(value string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(value)) }
	good := oauth2Form(credential).Encode()
	grantOnly := url.Values{"grant_type": {"client_credentials"}}.Encode()
	for _, test := range []struct{ name, body, authorization string }{
		{"form UTF-8 literal", good, ""},
		{"Basic overrides wrong form", grantOnly + "&client_id=unknown&client_secret=wrong", basic(credential.ID + ":" + credential.Secret)},
		{"invalid base64 falls back", good, "Basic %invalid"},
		{"invalid UTF-8 falls back", good, "Basic " + base64.StdEncoding.EncodeToString([]byte{0xff, ':', 'x'})},
		{"other scheme falls back", good, "Bearer unrelated"},
		{"case-insensitive Basic", grantOnly, "bAsIc " + base64.StdEncoding.EncodeToString([]byte(credential.ID+":"+credential.Secret))},
		{"first form values", good + "&grant_type=unsupported&client_id=unknown&client_secret=wrong", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, oauth2TokenPath+"?grant_type=ignored&client_id=ignored", test.body,
				map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Authorization": test.authorization})
			requireOAuth2Success(t, status, headers, body)
		})
	}
	for _, test := range []struct {
		name, path, body, contentType, authorization string
		status                                       int
		title, description                           string
	}{
		{name: "grant missing", body: "", status: 400, title: "invalid_request", description: "The parameter grant_type is required."},
		{name: "JSON ignored", body: `{"grant_type":"client_credentials","client_id":"ignored","client_secret":"ignored"}`, contentType: "application/json", status: 400, title: "invalid_request", description: "The parameter grant_type is required."},
		{name: "query ignored", path: "?" + good, status: 400, title: "invalid_request", description: "The parameter grant_type is required."},
		{name: "empty grant", body: "grant_type=", status: 400, title: "unsupported_grant_type", description: "The parameter grant_type  is not supported."},
		{name: "case-sensitive grant", body: "grant_type=CLIENT_CREDENTIALS", status: 400, title: "unsupported_grant_type", description: "The parameter grant_type CLIENT_CREDENTIALS is not supported."},
		{name: "grant before Basic", body: "grant_type=unsupported", authorization: basic(credential.ID + ":" + credential.Secret), status: 400, title: "unsupported_grant_type", description: "The parameter grant_type unsupported is not supported."},
		{name: "credentials missing", body: grantOnly, status: 401, title: "invalid_client", description: "Client authentication failed."},
		{name: "no-colon Basic overrides form", body: good, authorization: basic(credential.ID), status: 401, title: "invalid_client", description: "Client authentication failed."},
		{name: "empty Basic overrides form", body: good, authorization: basic(":"), status: 401, title: "invalid_client", description: "Client authentication failed."},
		{name: "wrong Basic overrides form", body: good, authorization: basic(credential.ID + ":wrong"), status: 401, title: "invalid_client", description: "The request you have made requires authentication."},
		{name: "Basic is not URL decoded", body: good, authorization: basic(credential.ID + ":" + url.QueryEscape(credential.Secret)), status: 401, title: "invalid_client", description: "The request you have made requires authentication."},
		{name: "first secret wins", body: url.Values{"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {"wrong", credential.Secret}}.Encode(), status: 401, title: "invalid_client", description: "The request you have made requires authentication."},
		{name: "unknown credential", body: url.Values{"grant_type": {"client_credentials"}, "client_id": {"unknown"}, "client_secret": {"nonempty"}}.Encode(), status: 404, title: "other_error", description: "An unknown error occurred and failed to get an OAuth2.0 access token."},
	} {
		t.Run(test.name, func(t *testing.T) {
			contentType := test.contentType
			if contentType == "" {
				contentType = "application/x-www-form-urlencoded"
			}
			status, headers, body := request(t, instance, http.MethodPost, oauth2TokenPath+test.path, test.body,
				map[string]string{"Content-Type": contentType, "Authorization": test.authorization})
			assertOAuth2Error(t, instance, status, headers, body, test.status, test.title, test.description)
		})
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		status, headers, body := request(t, instance, method, oauth2TokenPath, "", nil)
		if method == http.MethodHead {
			assert.Equal(t, http.StatusMethodNotAllowed, status)
			assert.Empty(t, body)
			continue
		}
		assertOAuth2Error(t, instance, status, headers, body, http.StatusMethodNotAllowed, "other_error", "The method is not allowed for the requested URL.")
	}
}

func TestIdentityOAuth2TokensRetainApplicationCredentialAccessRules(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	credential, err := applicationcredentials.Create(t.Context(), identity, tokenUserID(t, provider), applicationcredentials.CreateOpts{
		Name: "oauth2-access-rules", AccessRules: []applicationcredentials.AccessRule{{Service: "compute", Path: "/v2.1/servers", Method: "GET"}},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, credential.AccessRules, 1)
	status, headers, body := request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	bearer := requireOAuth2Success(t, status, headers, body)
	inspect := map[string]string{"X-Auth-Token": provider.Token(), "X-Subject-Token": bearer}
	status, _, body = request(t, instance, http.MethodGet, tokensPath, "", inspect)
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	inspect["OpenStack-Identity-Access-Rules"] = "1.0"
	status, _, body = request(t, instance, http.MethodGet, tokensPath, "", inspect)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var result struct {
		Token struct {
			Methods    []string `json:"methods"`
			Credential struct {
				ID         string                              `json:"id"`
				Restricted bool                                `json:"restricted"`
				Rules      []applicationcredentials.AccessRule `json:"access_rules"`
			} `json:"application_credential"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	assert.Equal(t, []string{"application_credential"}, result.Token.Methods)
	assert.Equal(t, credential.ID, result.Token.Credential.ID)
	assert.True(t, result.Token.Credential.Restricted)
	assert.Equal(t, credential.AccessRules, result.Token.Credential.Rules)
	assert.NotContains(t, string(body), credential.Secret)
}
