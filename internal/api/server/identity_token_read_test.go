package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L278-L317
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L20-L104
func TestGophercloudReadsAndValidatesOwnKeystoneTokens(t *testing.T) {
	instance := startServer(t, "")
	caller := authenticate(t, instance)
	subject := authenticate(t, instance)
	require.NotEqual(t, caller.Token(), subject.Token())
	client := identityClient(t, caller, instance.URL)
	ctx := t.Context()
	userID := tokenUserID(t, caller)
	credential, err := applicationcredentials.Create(ctx, client, userID,
		applicationcredentials.CreateOpts{Name: "token-reader"}).Extract()
	require.NoError(t, err)
	delegated, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint:            instance.URL + identityPath,
		ApplicationCredentialID:     credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)
	for name, provider := range map[string]*gophercloud.ProviderClient{
		"password subject":               subject,
		"application credential subject": delegated,
	} {
		t.Run(name, func(t *testing.T) {
			issued, ok := provider.GetAuthResult().(tokens.CreateResult)
			require.True(t, ok)
			expectedToken, err := issued.ExtractToken()
			require.NoError(t, err)
			expectedCatalog, err := issued.ExtractServiceCatalog()
			require.NoError(t, err)
			for range 2 {
				read := tokens.Get(ctx, client, provider.Token())
				require.NoError(t, read.Err)
				readToken, err := read.ExtractToken()
				require.NoError(t, err)
				catalog, err := read.ExtractServiceCatalog()
				require.NoError(t, err)
				user, err := read.ExtractUser()
				require.NoError(t, err)

				assert.Equal(t, expectedToken, readToken)
				assert.Equal(t, provider.Token(), readToken.ID)
				assert.Equal(t, userID, user.ID)
				assert.Equal(t, expectedCatalog, catalog)
				assert.Equal(t, issued.Body, read.Body)
				valid, err := tokens.Validate(ctx, client, provider.Token())
				require.NoError(t, err)
				assert.True(t, valid)
			}
		})
	}
	delegatedRead := tokens.Get(ctx, identityClient(t, delegated, instance.URL), subject.Token())
	require.NoError(t, delegatedRead.Err)
	issuedSubject, ok := subject.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	assert.Equal(t, issuedSubject.Body, delegatedRead.Body)
	callerToken := caller.Token()
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/identity/invalidate-token", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken, "X-Subject-Token": subject.Token()})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, applicationcredentials.Delete(ctx, client, userID, credential.ID).ExtractErr())
	for _, invalidSubject := range []string{subject.Token(), delegated.Token(), "unknown-subject"} {
		valid, err := tokens.Validate(ctx, client, invalidSubject)
		require.NoError(t, err)
		assert.False(t, valid)
		read := tokens.Get(ctx, client, invalidSubject)
		assert.True(t, gophercloud.ResponseCodeIs(read.Err, http.StatusNotFound), "%v", read.Err)
	}
	assert.Equal(t, callerToken, caller.Token())
	valid, err := tokens.Validate(ctx, client, callerToken)
	require.NoError(t, err)
	assert.True(t, valid)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L294-L317
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L77-L104
func TestKeystoneTokenIntrospectionWire(t *testing.T) {
	instance := startServer(t, "")
	status, issuedHeaders, issuedBody := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	require.Equal(t, http.StatusCreated, status, "%s", issuedBody)
	subject := issuedHeaders.Get("X-Subject-Token")
	require.NotEmpty(t, subject)
	caller := authenticate(t, instance)
	require.NotEqual(t, caller.Token(), subject)
	auth := map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": subject}
	var issued struct {
		Token map[string]json.RawMessage `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issuedBody, &issued))
	assert.JSONEq(t, `false`, string(issued.Token["is_domain"]))
	require.Contains(t, issued.Token, "audit_ids")
	require.Contains(t, issued.Token, "issued_at")
	require.Contains(t, issued.Token, "expires_at")
	require.Contains(t, issued.Token, "catalog")
	delete(issued.Token, "catalog")
	withoutCatalog, err := json.Marshal(issued)
	require.NoError(t, err)
	for _, tc := range []struct {
		query    string
		expected []byte
	}{
		{"", issuedBody},
		{"?allow_expired=true&ignored=1", issuedBody},
		{"?nocatalog", withoutCatalog},
		{"?nocatalog=false", withoutCatalog},
	} {
		t.Run(tc.query, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, tokensPath+tc.query, "", auth)
			headStatus, headHeaders, headBody := request(t, instance, http.MethodHead, tokensPath+tc.query, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, subject, headers.Get("X-Subject-Token"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			assert.JSONEq(t, string(tc.expected), string(body))
			assert.Equal(t, http.StatusOK, headStatus)
			requireJSON(t, headHeaders)
			assert.Equal(t, subject, headHeaders.Get("X-Subject-Token"))
			assert.Empty(t, headBody)
		})
	}
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/rbac_enforcer/enforcer.py#L258-L283
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/token.py#L57-L77
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L139-L152
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/exception.py#L519-L520
func TestKeystoneTokenIntrospectionErrors(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	caller := authenticate(t, instance)
	subject := authenticate(t, instance)
	foreign := authenticateSecond(t, instance)
	revokedForeign := authenticateSecond(t, instance)
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/identity/invalidate-token", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken, "X-Subject-Token": revokedForeign.Token()})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	errorBody := func(status int, message string) string {
		return fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`, status, http.StatusText(status), message)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		action := "identity:validate_token"
		if method == http.MethodHead {
			action = "identity:check_token"
		}
		for _, tc := range []struct {
			name    string
			headers map[string]string
			status  int
			message string
		}{
			{
				name: "missing caller", headers: map[string]string{"X-Subject-Token": subject.Token()},
				status: http.StatusUnauthorized, message: "A valid authentication token is required.",
			},
			{
				name: "invalid caller before missing subject", headers: map[string]string{"X-Auth-Token": "invalid"},
				status: http.StatusUnauthorized, message: "A valid authentication token is required.",
			},
			{
				name:    "invalid caller before unknown subject",
				headers: map[string]string{"X-Auth-Token": "invalid", "X-Subject-Token": "unknown-subject"},
				status:  http.StatusUnauthorized, message: "A valid authentication token is required.",
			},
			{
				name: "missing subject", headers: map[string]string{"X-Auth-Token": caller.Token()},
				status:  http.StatusForbidden,
				message: "You are not authorized to perform the requested action: " + action + ".",
			},
			{
				name: "empty subject", headers: map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": ""},
				status: http.StatusNotFound, message: "No token in the request",
			},
			{
				name: "unknown subject", headers: map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": "unknown-subject"},
				status: http.StatusNotFound, message: "Could not find token: unknown-subject.",
			},
			{
				name: "foreign subject", headers: map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": foreign.Token()},
				status:  http.StatusForbidden,
				message: "You are not authorized to perform the requested action: " + action + ".",
			},
			{
				name: "revoked foreign subject", headers: map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": revokedForeign.Token()},
				status: http.StatusNotFound, message: "Could not find token: " + revokedForeign.Token() + ".",
			},
		} {
			t.Run(method+" "+tc.name, func(t *testing.T) {
				status, headers, body := request(t, instance, method, tokensPath, "", tc.headers)

				requireJSON(t, headers)
				assert.Equal(t, tc.status, status, "%s", body)
				assert.Empty(t, headers.Get("X-Subject-Token"))
				if method == http.MethodHead {
					assert.Empty(t, body)
					return
				}
				assert.JSONEq(t, errorBody(tc.status, tc.message), string(body))
				if tc.status == http.StatusUnauthorized {
					assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
				}
			})
		}
	}
}
