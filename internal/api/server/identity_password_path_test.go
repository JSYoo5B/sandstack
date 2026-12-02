package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L360-L382
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1690-L1722
func TestGophercloudChangesPasswordWithEscapedUserID(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, otherSession, second := authenticate(t, instance), authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := identityClient(t, primary, instance.URL), t.Context()
	userID := tokenUserID(t, primary)
	credential, err := applicationcredentials.Create(ctx, client, userID,
		applicationcredentials.CreateOpts{Name: "encoded password session"}).Extract()
	require.NoError(t, err)
	delegated, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, ApplicationCredentialID: credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)
	escaped := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
	const nextPassword = "rotated%2F+password"

	err = users.ChangePassword(ctx, client, escaped, users.ChangePasswordOpts{
		OriginalPassword: password, Password: nextPassword,
	}).ExtractErr()

	require.NoError(t, err)
	for _, invalidated := range []*gophercloud.ProviderClient{primary, otherSession, delegated} {
		_, err := users.Get(ctx, identityClient(t, invalidated, instance.URL), userID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	}
	_, err = users.Get(ctx, identityClient(t, second, instance.URL), tokenUserID(t, second)).Extract()
	require.NoError(t, err)
	options := gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, Username: username, DomainName: "Default", TenantName: projectName,
	}
	for _, incorrect := range []string{password, "rotated/+password", "rotated%2F password"} {
		options.Password = incorrect
		_, err := openstack.AuthenticatedClient(ctx, options)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	}
	options.Password = nextPassword
	rotated, err := openstack.AuthenticatedClient(ctx, options)
	require.NoError(t, err)
	assert.Equal(t, userID, tokenUserID(t, rotated))
	assert.Equal(t, tokenProjectID(t, primary), tokenProjectID(t, rotated))
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/schema.py#L395-L415
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1690-L1722
func TestKeystonePasswordRouteDecodesUserIDOnce(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	userID, ctx := tokenUserID(t, provider), t.Context()
	escaped := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
	path := identityPath + "/users/" + escaped + "/password"
	const nextPassword = "wire%2F+password"
	status, headers, body := request(t, instance, http.MethodPost, path,
		fmt.Sprintf(`{"user":{"original_password":%q,"password":42}}`, password), nil)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"error":{"code":400,"title":"Bad Request","message":"Expected a user object with original_password and password strings."}}`, string(body))
	for _, rejected := range []struct{ path, original string }{
		{path, "incorrect original"},
		{identityPath + "/users/unknown%2Duser/password", password},
		{identityPath + "/users/%25" + escaped[1:] + "/password", password},
	} {
		status, headers, body := request(t, instance, http.MethodPost, rejected.path,
			fmt.Sprintf(`{"user":{"original_password":%q,"password":%q}}`, rejected.original, nextPassword), nil)
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"Error when changing user password: Invalid user / password"}}`, string(body))
		assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
		assert.NotContains(t, string(body), nextPassword)
		assert.NotContains(t, string(body), rejected.original)
	}
	_, err := users.Get(ctx, identityClient(t, provider, instance.URL), userID).Extract()
	require.NoError(t, err)
	_ = authenticate(t, instance)

	status, headers, body = request(t, instance, http.MethodPost, path,
		fmt.Sprintf(`{"user":{"original_password":%q,"password":%q}}`, password, nextPassword), nil)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	assert.Empty(t, headers.Get("X-Subject-Token"))
	options := gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, Username: username, Password: nextPassword,
		DomainName: "Default", TenantName: projectName,
	}
	rotated, err := openstack.AuthenticatedClient(ctx, options)
	require.NoError(t, err)
	assert.Equal(t, userID, tokenUserID(t, rotated))
	status, _, body = request(t, instance, http.MethodPost, path,
		fmt.Sprintf(`{"user":{"original_password":%q,"password":%q}}`, nextPassword, nextPassword), nil)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	_, err = users.Get(ctx, identityClient(t, rotated, instance.URL), userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	_, err = openstack.AuthenticatedClient(ctx, options)
	require.NoError(t, err)
}
