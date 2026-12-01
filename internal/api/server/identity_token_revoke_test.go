package server_test

import (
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

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L338-L357
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L410
func TestGophercloudRevokesOneKeystoneToken(t *testing.T) {
	instance := startServer(t, "")
	caller := authenticate(t, instance)
	subject := authenticate(t, instance)
	other := authenticate(t, instance)
	client := identityClient(t, caller, instance.URL)
	ctx := t.Context()
	callerToken := caller.Token()

	result := tokens.Revoke(ctx, client, subject.Token())

	require.NoError(t, result.Err)
	valid, err := tokens.Validate(ctx, client, subject.Token())
	require.NoError(t, err)
	assert.False(t, valid)
	read := tokens.Get(ctx, client, subject.Token())
	assert.True(t, gophercloud.ResponseCodeIs(read.Err, http.StatusNotFound), "%v", read.Err)
	for _, unaffected := range []string{callerToken, other.Token()} {
		valid, err := tokens.Validate(ctx, client, unaffected)
		require.NoError(t, err)
		assert.True(t, valid)
	}
	assert.Equal(t, callerToken, caller.Token())

	require.NoError(t, tokens.Revoke(ctx, client, callerToken).Err)

	read = tokens.Get(ctx, client, other.Token())
	assert.True(t, gophercloud.ResponseCodeIs(read.Err, http.StatusUnauthorized), "%v", read.Err)
	otherClient := identityClient(t, other, instance.URL)
	valid, err = tokens.Validate(ctx, otherClient, other.Token())
	require.NoError(t, err)
	assert.True(t, valid)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/token.py#L44-L46
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/token.py#L78-L85
func TestGophercloudRevokesTokenWithRestrictedApplicationCredential(t *testing.T) {
	instance := startServer(t, "")
	subject := authenticate(t, instance)
	ctx := t.Context()
	identity := identityClient(t, subject, instance.URL)
	credential, err := applicationcredentials.Create(ctx, identity, tokenUserID(t, subject),
		applicationcredentials.CreateOpts{Name: "revocation-client"}).Extract()
	require.NoError(t, err)
	newProvider := func() *gophercloud.ProviderClient {
		t.Helper()
		provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
			IdentityEndpoint:            instance.URL + identityPath,
			ApplicationCredentialID:     credential.ID,
			ApplicationCredentialSecret: credential.Secret,
		})
		require.NoError(t, err)
		return provider
	}
	delegated := newProvider()
	client := identityClient(t, delegated, instance.URL)

	err = tokens.Revoke(ctx, client, subject.Token()).Err

	require.NoError(t, err)
	valid, err := tokens.Validate(ctx, client, subject.Token())
	require.NoError(t, err)
	assert.False(t, valid)
	valid, err = tokens.Validate(ctx, client, delegated.Token())
	require.NoError(t, err)
	assert.True(t, valid)
	newSession := newProvider()
	assert.NotEqual(t, delegated.Token(), newSession.Token())
	valid, err = tokens.Validate(ctx, client, newSession.Token())
	require.NoError(t, err)
	assert.True(t, valid)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L338-L357
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/rbac_enforcer/enforcer.py#L258-L283
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/exception.py#L519-L520
func TestKeystoneTokenRevocationWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	caller := authenticate(t, instance)
	foreign := authenticateSecond(t, instance)
	revokedForeign := authenticateSecond(t, instance)
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/identity/invalidate-token", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken, "X-Subject-Token": revokedForeign.Token()})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, tc := range []struct {
		name    string
		headers map[string]string
		status  int
		message string
	}{
		{
			name: "missing caller", headers: map[string]string{"X-Subject-Token": caller.Token()},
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
			message: "You are not authorized to perform the requested action: identity:revoke_token.",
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
			message: "You are not authorized to perform the requested action: identity:revoke_token.",
		},
		{
			name: "revoked foreign subject", headers: map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": revokedForeign.Token()},
			status: http.StatusNotFound, message: "Could not find token: " + revokedForeign.Token() + ".",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodDelete, tokensPath, "", tc.headers)

			requireJSON(t, headers)
			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
				tc.status, http.StatusText(tc.status), tc.message), string(body))
			assert.Empty(t, headers.Get("X-Subject-Token"))
			if tc.status == http.StatusUnauthorized {
				assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
			}
		})
	}
	client := identityClient(t, caller, instance.URL)
	valid, err := tokens.Validate(t.Context(), client, foreign.Token())
	require.Error(t, err)
	assert.False(t, valid)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	for _, query := range []string{"?cascade=true", "?cascade=false", "?allow_expired=true&cascade=false"} {
		t.Run(query, func(t *testing.T) {
			subject := authenticate(t, instance)
			auth := map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": subject.Token()}

			status, headers, body := request(t, instance, http.MethodDelete, tokensPath+query, "", auth)

			assert.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			assert.Empty(t, headers.Get("X-Subject-Token"))
			valid, err := tokens.Validate(t.Context(), client, subject.Token())
			require.NoError(t, err)
			assert.False(t, valid)
			status, _, body = request(t, instance, http.MethodDelete, tokensPath, "", auth)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found","message":%q}}`,
				"Could not find token: "+subject.Token()+"."), string(body))
			valid, err = tokens.Validate(t.Context(), client, caller.Token())
			require.NoError(t, err)
			assert.True(t, valid)
		})
	}
	self := map[string]string{"X-Auth-Token": caller.Token(), "X-Subject-Token": caller.Token()}
	status, _, body = request(t, instance, http.MethodDelete, tokensPath, "", self)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = request(t, instance, http.MethodGet, tokensPath, "", self)
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
}
