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
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L234-L247
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/user.py#L78-L88
func TestGophercloudReadsOwnUserWithEscapedID(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	for name, provider := range map[string]*gophercloud.ProviderClient{
		"primary": authenticate(t, instance), "second": authenticateSecond(t, instance),
	} {
		t.Run(name, func(t *testing.T) {
			client, userID := identityClient(t, provider, instance.URL), tokenUserID(t, provider)
			baseline, err := users.Get(t.Context(), client, userID).Extract()
			require.NoError(t, err)
			escaped := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])

			read, err := users.Get(t.Context(), client, escaped).Extract()

			require.NoError(t, err)
			assert.Equal(t, baseline, read)
			assert.Equal(t, userID, read.ID)
			assert.Equal(t, instance.URL+identityPath+"/users/"+userID, read.Links["self"])
		})
	}
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L152-L168
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/base.py#L23-L45
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py#L261-L268
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L764-L785
func TestKeystoneUserRoutesDecodeIDOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	publicOrigin := instance.URL
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	userID := tokenUserID(t, provider)
	foreignID := tokenUserID(t, second)
	escaped := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
	canonical, encoded := identityPath+"/users/"+userID, identityPath+"/users/"+escaped
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	credential, err := applicationcredentials.Create(t.Context(), identityClient(t, provider, instance.URL), userID,
		applicationcredentials.CreateOpts{Name: "encoded user reader"}).Extract()
	require.NoError(t, err)
	require.False(t, credential.Unrestricted)
	delegated, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, ApplicationCredentialID: credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)
	expected := fmt.Sprintf(`{"user":{
		"id":%q,"name":%q,"domain_id":"default","enabled":true,"options":{},
		"password_expires_at":null,"links":{"self":%q}
	}}`, userID, username, publicOrigin+canonical)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			for _, token := range []string{"", "invalid-token"} {
				status, headers, body := request(t, instance, method, encoded, "",
					map[string]string{"X-Auth-Token": token})
				require.Equal(t, http.StatusUnauthorized, status, "%s", body)
				requireJSON(t, headers)
				assert.Equal(t, `Keystone uri="`+publicOrigin+identityPath+`"`, headers.Get("WWW-Authenticate"))
				if method == http.MethodHead {
					assert.Empty(t, body)
				} else {
					assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The request you have made requires authentication."}}`, string(body))
				}
			}
			for _, denied := range []string{
				identityPath + "/users/" + foreignID,
				identityPath + "/users/" + fmt.Sprintf("%%%02X%s", foreignID[0], foreignID[1:]),
				identityPath + "/users/unknown%2Duser",
				identityPath + "/users/%25" + escaped[1:],
			} {
				status, headers, body := request(t, instance, method, denied, "",
					map[string]string{"X-Auth-Token": provider.Token()})
				require.Equal(t, http.StatusForbidden, status, "%s", body)
				requireJSON(t, headers)
				if method == http.MethodHead {
					assert.Empty(t, body)
				} else {
					assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform the requested action: identity:get_user."}}`, string(body))
				}
			}
			for _, authorized := range []struct{ name, token string }{
				{"scoped", provider.Token()}, {"unscoped", unscoped.Token()}, {"restricted", delegated.Token()},
			} {
				t.Run(authorized.name, func(t *testing.T) {
					auth := map[string]string{"X-Auth-Token": authorized.token}
					status, headers, baseline := request(t, instance, method, canonical, "", auth)
					require.Equal(t, http.StatusOK, status, "%s", baseline)
					requireJSON(t, headers)

					status, headers, body := request(t, instance, method, encoded+"?fields=id&ignored=true", "", auth)

					require.Equal(t, http.StatusOK, status, "%s", body)
					requireJSON(t, headers)
					assert.Equal(t, "no-store", headers.Get("Cache-Control"))
					if method == http.MethodHead {
						assert.Empty(t, baseline)
						assert.Empty(t, body)
					} else {
						assert.JSONEq(t, expected, string(baseline))
						assert.JSONEq(t, expected, string(body))
					}
				})
			}
		})
	}
}
