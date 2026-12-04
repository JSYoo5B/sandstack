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
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L234-L247
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/user.py#L17-L28
func TestGophercloudReadsOwnKeystoneUser(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	for name, fixture := range map[string]struct {
		provider *gophercloud.ProviderClient
		otherID  string
	}{
		"primary": {primary, tokenUserID(t, second)},
		"second":  {second, tokenUserID(t, primary)},
	} {
		t.Run(name, func(t *testing.T) {
			client := identityClient(t, fixture.provider, instance.URL)
			tokenResult, ok := fixture.provider.GetAuthResult().(tokens.CreateResult)
			require.True(t, ok)
			tokenUser, err := tokenResult.ExtractUser()
			require.NoError(t, err)

			user, err := users.Get(t.Context(), client, tokenUser.ID).Extract()

			require.NoError(t, err)
			assert.Equal(t, &users.User{
				ID: tokenUser.ID, Name: tokenUser.Name, DomainID: tokenUser.Domain.ID, Enabled: true,
				Options: map[string]any{}, Extra: map[string]any{},
				Links: map[string]any{"self": instance.URL + identityPath + "/users/" + tokenUser.ID},
			}, user)
			for _, inaccessibleID := range []string{fixture.otherID, "00000000000000000000000000000000"} {
				_, err := users.Get(t.Context(), client, inaccessibleID).Extract()

				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
			}
		})
	}

	identity := identityClient(t, primary, instance.URL)
	userID := tokenUserID(t, primary)
	credential, err := applicationcredentials.Create(t.Context(), identity, userID,
		applicationcredentials.CreateOpts{Name: "user-detail-reader"}).Extract()
	require.NoError(t, err)
	delegated, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint:            instance.URL + identityPath,
		ApplicationCredentialID:     credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)

	delegatedUser, err := users.Get(t.Context(), identityClient(t, delegated, instance.URL), userID).Extract()

	require.NoError(t, err)
	primaryUser, err := users.Get(t.Context(), identity, userID).Extract()
	require.NoError(t, err)
	assert.Equal(t, primaryUser, delegatedUser)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/identity/backends/sql.py#L264-L266
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/identity/backends/sql_model.py#L261-L268
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/identity/backends/base.py#L23-L45
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/server/flask/common.py#L764-L785
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/validation/__init__.py#L95-L119
func TestKeystoneOwnUserDetailWire(t *testing.T) {
	const publicOrigin = "https://identity.example.test"
	instance := startServerWithSecondFixture(t, publicOrigin)
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	userID := tokenUserID(t, provider)
	path := identityPath + "/users/" + userID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	expected := fmt.Sprintf(`{"user":{
		"id":%q,"name":%q,"domain_id":"default","enabled":true,
		"options":{},"password_expires_at":null,"links":{"self":%q}
	}}`, userID, username, publicOrigin+path)
	for _, query := range []string{"", "?fields=id", "?name=another-user&ignored=true"} {
		t.Run("query "+query, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, path+query, "", auth)
			headStatus, headHeaders, headBody := request(t, instance, http.MethodHead, path+query, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			assert.Equal(t, http.StatusOK, headStatus)
			requireJSON(t, headHeaders)
			assert.Empty(t, headBody)
			var response struct {
				User map[string]json.RawMessage `json:"user"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.NotContains(t, response.User, "password")
			assert.NotContains(t, response.User, "default_project_id")
		})
	}

	for _, inaccessibleID := range []string{tokenUserID(t, second), "00000000000000000000000000000000"} {
		path := identityPath + "/users/" + inaccessibleID
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		headStatus, _, headBody := request(t, instance, http.MethodHead, path, "", auth)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden",`+
			`"message":"You are not authorized to perform the requested action: identity:get_user."}}`, string(body))
		assert.Equal(t, http.StatusForbidden, headStatus)
		assert.Empty(t, headBody)
	}
	for _, auth := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		headStatus, _, headBody := request(t, instance, http.MethodHead, path, "", auth)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
		assert.Equal(t, `Keystone uri="`+publicOrigin+identityPath+`"`, headers.Get("WWW-Authenticate"))
		assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",`+
			`"message":"The request you have made requires authentication."}}`, string(body))
		assert.Equal(t, http.StatusUnauthorized, headStatus)
		assert.Empty(t, headBody)
	}
}
