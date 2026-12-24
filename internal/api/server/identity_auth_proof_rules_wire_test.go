package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertAuthError(t *testing.T, instance *httptest.Server, body string, status int, message string) {
	t.Helper()
	actual, headers, data := request(t, instance, http.MethodPost, tokensPath, body, nil)
	assert.Equal(t, status, actual, "%s", data)
	assert.Empty(t, headers.Get("X-Subject-Token"))
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
		status, http.StatusText(status), message), string(data))
}

func tokenProof(token, scope string) string {
	if scope != "" {
		scope = `,"scope":` + scope
	}
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}}%s}}`, token, scope)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/token.py#L87-L93
func TestSystemTokenIsRefusedAsProofForProjectAndDomainScopes(t *testing.T) {
	const message = "You are not authorized to perform the requested action: Using a system-scoped token to " +
		"create a project-scoped or domain-scoped token is not allowed.."
	instance := startServer(t, "")
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID
	projectScope := fmt.Sprintf(`{"project":{"id":%q}}`, bootstrapProjectID)

	assertAuthError(t, instance, tokenProof(system, projectScope), http.StatusForbidden, message)
	assertAuthError(t, instance, tokenProof(system, `{"domain":{"id":"default"}}`), http.StatusForbidden, message)
	assertAuthError(t, instance, tokenProof(system, `{"project":{"id":"absent"}}`), http.StatusUnauthorized,
		"The request you have made requires authentication.")
	for _, scope := range []string{"", `"unscoped"`, `{"system":{"all":true}}`} {
		status, _, data := request(t, instance, http.MethodPost, tokensPath, tokenProof(system, scope), nil)
		assert.Equal(t, http.StatusCreated, status, "%s: %s", scope, data)
	}
	project := issueAdminToken(t, instance, "").ID
	status, _, data := request(t, instance, http.MethodPost, tokensPath, tokenProof(project, `{"system":{"all":true}}`), nil)
	assert.Equal(t, http.StatusCreated, status, "%s", data)
}

func TestGophercloudCannotRescopeASystemTokenToAProject(t *testing.T) {
	instance := startServer(t, "")
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID

	_, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, TokenID: system,
		Scope: &gophercloud.AuthScope{ProjectID: bootstrapProjectID},
	})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/token.py#L35-L37
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L256-L277
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L406-L407
func TestTokenWithAccessRulesIsNeitherProofNorRevocable(t *testing.T) {
	const message = "Failed to validate token"
	instance := startServer(t, "")
	ruled := ruledCredentialProvider(t, instance,
		applicationcredentials.AccessRule{Service: "compute", Method: "GET", Path: "/v2.1/servers"}).Token()
	owner := authenticate(t, instance).Token()
	foreign := issueAdminToken(t, instance, "").ID

	assertAuthError(t, instance, tokenProof(ruled, ""), http.StatusNotFound, message)
	for _, headers := range []map[string]string{
		{"X-Auth-Token": owner, "X-Subject-Token": ruled},
		{"X-Auth-Token": owner, "X-Subject-Token": ruled, "OpenStack-Identity-Access-Rules": "1.0"},
	} {
		status, _, data := request(t, instance, http.MethodDelete, tokensPath, "", headers)
		assert.Equal(t, http.StatusNotFound, status, "%s", data)
		assert.Contains(t, string(data), message)
	}
	status, _, data := request(t, instance, http.MethodDelete, tokensPath, "", map[string]string{
		"X-Auth-Token": owner, "X-Subject-Token": foreign, "OpenStack-Identity-Access-Rules": "1.0",
	})
	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	status, _, data = request(t, instance, http.MethodGet, tokensPath, "", map[string]string{
		"X-Auth-Token": owner, "X-Subject-Token": ruled, "OpenStack-Identity-Access-Rules": "1.0",
	})
	assert.Equal(t, http.StatusOK, status, "%s", data)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L247-L270
func TestApplicationCredentialNameLookupReportsItsUser(t *testing.T) {
	const unauthorized = "The request you have made requires authentication."
	instance := startServer(t, "")
	named := func(user string) string {
		return `{"auth":{"identity":{"methods":["application_credential"],` +
			`"application_credential":{"name":"absent","secret":"s","user":` + user + `}}}}`
	}

	assertAuthError(t, instance, named(`{"name":"nobody","domain":{"id":"default"}}`),
		http.StatusNotFound, "Could not find user: nobody.")
	assertAuthError(t, instance, named(`{"domain":{"id":"default"}}`),
		http.StatusInternalServerError, "An unexpected error prevented the server from fulfilling your request.")
	assertAuthError(t, instance, named(`{"name":"nobody","domain":{"id":"absent"}}`),
		http.StatusUnauthorized, unauthorized)
	assertAuthError(t, instance, named(`{"id":"nobody"}`), http.StatusUnauthorized, unauthorized)
	assertAuthError(t, instance, named(`{"name":"admin","domain":{"name":"Default"}}`),
		http.StatusUnauthorized, unauthorized)

	_, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, Username: "nobody", DomainName: "Default",
		ApplicationCredentialName: "absent", ApplicationCredentialSecret: "s",
	})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L311-L319
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/application.py#L205-L208
func TestStringScopeNamingAScopeKindIsABadRequest(t *testing.T) {
	instance := startServer(t, "")

	for _, scope := range []string{`"project"`, `"domain"`, `"OS-TRUST:trust"`} {
		assertAuthError(t, instance, tokenProof("unused", scope), http.StatusBadRequest,
			"string indices must be integers, not 'str'")
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L56-L66
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L201-L216
func TestTokenExpiresAtItsReportedSecond(t *testing.T) {
	var elapsed atomic.Int64
	start := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC).Add(700 * time.Millisecond)
	instance := startServerWithClock(t, func() time.Time { return start.Add(time.Duration(elapsed.Load())) })
	token, body := issueToken(t, instance, scopedPasswordRequest)
	var issued struct {
		Token struct {
			ExpiresAt time.Time `json:"expires_at"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	readAt := func(at time.Time) int {
		elapsed.Store(int64(at.Sub(start)))
		status, _ := keystoneRequest(t, instance, token, http.MethodGet, "/auth/projects", "")
		return status
	}

	assert.Equal(t, http.StatusOK, readAt(issued.Token.ExpiresAt.Add(-time.Millisecond)))
	assert.Equal(t, http.StatusUnauthorized, readAt(issued.Token.ExpiresAt))
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/render_token.py#L97-L104
func TestScopedTokenKeepsAnEmptyCatalog(t *testing.T) {
	instance := startServer(t, "")
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID
	status, data := keystoneRequest(t, instance, system, http.MethodGet, "/services", "")
	require.Equal(t, http.StatusOK, status)
	var stored struct{ Services []struct{ ID string } }
	require.NoError(t, json.Unmarshal(data, &stored))
	require.NotEmpty(t, stored.Services)
	for _, service := range stored.Services {
		status, data = keystoneRequest(t, instance, system, http.MethodDelete, "/services/"+service.ID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}

	catalogOf := func(path, body string) (any, bool) {
		status, _, data := request(t, instance, http.MethodPost, tokensPath+path, body, nil)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var issued struct{ Token map[string]any }
		require.NoError(t, json.Unmarshal(data, &issued))
		catalog, present := issued.Token["catalog"]
		return catalog, present
	}

	catalog, present := catalogOf("", scopedPasswordRequest)
	assert.True(t, present)
	assert.Equal(t, []any{}, catalog)
	_, present = catalogOf("?nocatalog", scopedPasswordRequest)
	assert.False(t, present)
	_, present = catalogOf("", tokenProof(authenticate(t, instance).Token(), `"unscoped"`))
	assert.False(t, present)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L470-L489
func TestOAuth1AuthenticationNamesItsDisabledProject(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	consumer, err := oauth1.CreateConsumer(t.Context(), client, oauth1.CreateConsumerOpts{}).Extract()
	require.NoError(t, err)
	requested := requestOAuth1Token(t, client, consumer, oauth1.HMACSHA1)
	authorized, err := oauth1.AuthorizeToken(t.Context(), client, requested.OAuthToken,
		oauth1.AuthorizeTokenOpts{Roles: []oauth1.Role{{ID: adminRoleID}}}).Extract()
	require.NoError(t, err)
	access := exchangeOAuth1Token(t, client, consumer, requested, authorized.OAuthVerifier, oauth1.HMACSHA1)
	disabled := false
	system := domainAdminClient(t, instance, true)
	require.NoError(t, projects.Update(t.Context(), system, bootstrapProjectID,
		projects.UpdateOpts{Enabled: &disabled}).Err)

	client.ProviderClient.SetToken("")
	_, err = oauth1.Create(t.Context(), client, oauth1.AuthOptions{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthToken: access.OAuthToken, OAuthTokenSecret: access.OAuthTokenSecret,
		OAuthSignatureMethod: oauth1.HMACSHA1,
	}).ExtractToken()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.ErrorContains(t, err,
		"Unable to validate token because project "+bootstrapProjectID+" is disabled")
}

func TestGophercloudReadsATokenIssuedFromASystemToken(t *testing.T) {
	instance := startServer(t, "")
	system := domainAdminClient(t, instance, true)

	issued, err := tokens.Create(t.Context(), system, &tokens.AuthOptions{
		TokenID: system.Token(), Scope: tokens.Scope{System: true},
	}).ExtractToken()

	require.NoError(t, err)
	assert.NotEqual(t, system.Token(), issued.ID)
}
