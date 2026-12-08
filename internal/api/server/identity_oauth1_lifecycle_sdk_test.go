package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requestOAuth1Token(t *testing.T, client *gophercloud.ServiceClient, consumer *oauth1.Consumer,
	method oauth1.SignatureMethod) *oauth1.Token {
	t.Helper()
	before := time.Now().UTC()
	result := oauth1.RequestToken(t.Context(), client, oauth1.RequestTokenOpts{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthSignatureMethod: method, RequestedProjectID: bootstrapProjectID,
	})
	requested, err := result.Extract()
	require.NoError(t, err)
	assert.Equal(t, oauth1.OAuth1TokenContentType, result.Header.Get("Content-Type"))
	require.Regexp(t, keystoneID, requested.OAuthToken)
	require.Regexp(t, keystoneID, requested.OAuthTokenSecret)
	require.NotNil(t, requested.OAuthExpiresAt)
	assert.False(t, requested.OAuthExpiresAt.Before(before.Add(8*time.Hour).Truncate(time.Second)))
	assert.False(t, requested.OAuthExpiresAt.After(time.Now().UTC().Add(8*time.Hour)))
	return requested
}

func exchangeOAuth1Token(t *testing.T, client *gophercloud.ServiceClient, consumer *oauth1.Consumer,
	requested *oauth1.Token, verifier string, method oauth1.SignatureMethod) *oauth1.Token {
	t.Helper()
	before := time.Now().UTC()
	result := oauth1.CreateAccessToken(t.Context(), client, oauth1.CreateAccessTokenOpts{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthToken: requested.OAuthToken, OAuthTokenSecret: requested.OAuthTokenSecret,
		OAuthVerifier: verifier, OAuthSignatureMethod: method,
	})
	access, err := result.Extract()
	require.NoError(t, err)
	assert.Equal(t, oauth1.OAuth1TokenContentType, result.Header.Get("Content-Type"))
	require.Regexp(t, keystoneID, access.OAuthToken)
	require.Regexp(t, keystoneID, access.OAuthTokenSecret)
	require.NotNil(t, access.OAuthExpiresAt)
	assert.False(t, access.OAuthExpiresAt.Before(before.Add(24*time.Hour).Truncate(time.Second)))
	assert.False(t, access.OAuthExpiresAt.After(time.Now().UTC().Add(24*time.Hour)))
	return access
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 OAuth1 endpoints,
// SQL token storage and auth/plugins/oauth1.py; signatures come from real SDK calls.
func TestGophercloudDelegatesOAuth1Authorization(t *testing.T) {
	for _, method := range []oauth1.SignatureMethod{oauth1.HMACSHA1, oauth1.PLAINTEXT} {
		t.Run(string(method), func(t *testing.T) {
			instance := startServer(t, "")
			client := domainAdminClient(t, instance, false)
			consumer, err := oauth1.CreateConsumer(t.Context(), client, oauth1.CreateConsumerOpts{Description: "delegated lifecycle"}).Extract()
			require.NoError(t, err)
			custom, err := roles.Create(t.Context(), client, roles.CreateOpts{Name: "delegated custom role"}).Extract()
			require.NoError(t, err)
			require.NoError(t, roles.Assign(t.Context(), client, custom.ID, roles.AssignOpts{
				UserID: bootstrapAdminUserID, ProjectID: bootstrapProjectID,
			}).ExtractErr())
			// Grant mutation revokes the previous authorizer token.
			client = domainAdminClient(t, instance, false)
			requested := requestOAuth1Token(t, client, consumer, method)
			authorized, err := oauth1.AuthorizeToken(t.Context(), client, requested.OAuthToken, oauth1.AuthorizeTokenOpts{
				Roles: []oauth1.Role{{ID: adminRoleID}, {Name: custom.Name}},
			}).Extract()
			require.NoError(t, err)
			require.Regexp(t, `^[abcdefghkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789]{8}$`, authorized.OAuthVerifier)
			characters := make(map[rune]bool)
			for _, character := range authorized.OAuthVerifier {
				characters[character] = true
			}
			assert.Len(t, characters, 8)
			access := exchangeOAuth1Token(t, client, consumer, requested, authorized.OAuthVerifier, method)
			read, err := oauth1.GetAccessToken(t.Context(), client, bootstrapAdminUserID, access.OAuthToken).Extract()
			require.NoError(t, err)
			want := oauth1.AccessToken{ID: access.OAuthToken, ConsumerID: consumer.ID,
				ProjectID: bootstrapProjectID, AuthorizingUserID: bootstrapAdminUserID, ExpiresAt: access.OAuthExpiresAt}
			assert.Equal(t, &want, read)
			pages, err := oauth1.ListAccessTokens(client, bootstrapAdminUserID).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := oauth1.ExtractAccessTokens(pages)
			require.NoError(t, err)
			assert.Equal(t, []oauth1.AccessToken{want}, listed)
			rolePages, err := oauth1.ListAccessTokenRoles(client, bootstrapAdminUserID, access.OAuthToken).AllPages(t.Context())
			require.NoError(t, err)
			tokenRoles, err := oauth1.ExtractAccessTokenRoles(rolePages)
			require.NoError(t, err)
			assert.ElementsMatch(t, []oauth1.AccessTokenRole{{ID: adminRoleID, Name: "admin"}, {ID: custom.ID, Name: custom.Name}}, tokenRoles)
			role, err := oauth1.GetAccessTokenRole(t.Context(), client, bootstrapAdminUserID, access.OAuthToken, custom.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, &oauth1.AccessTokenRole{ID: custom.ID, Name: custom.Name}, role)
			opts := oauth1.AuthOptions{OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
				OAuthToken: access.OAuthToken, OAuthTokenSecret: access.OAuthTokenSecret, OAuthSignatureMethod: method}
			auth := oauth1.Create(t.Context(), client, opts)
			issued, err := auth.ExtractToken()
			require.NoError(t, err)
			user, err := auth.ExtractUser()
			require.NoError(t, err)
			assert.Equal(t, bootstrapAdminUserID, user.ID)
			project, err := auth.ExtractProject()
			require.NoError(t, err)
			assert.Equal(t, bootstrapProjectID, project.ID)
			effective, err := auth.ExtractRoles()
			require.NoError(t, err)
			var effectiveIDs []string
			for _, role := range effective {
				effectiveIDs = append(effectiveIDs, role.ID)
			}
			assert.Contains(t, effectiveIDs, adminRoleID)
			assert.Contains(t, effectiveIDs, custom.ID)
			catalog, err := auth.ExtractServiceCatalog()
			require.NoError(t, err)
			assert.NotEmpty(t, catalog.Entries)
			baseline, err := users.Get(t.Context(), client, bootstrapAdminUserID).Extract()
			require.NoError(t, err)
			delegated := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{TokenID: issued.ID}, Endpoint: client.Endpoint}
			current, err := users.Get(t.Context(), delegated, bootstrapAdminUserID).Extract()
			require.NoError(t, err)
			assert.Equal(t, baseline, current)

			system := domainAdminClient(t, instance, true)
			require.NoError(t, roles.Unassign(t.Context(), system, custom.ID, roles.UnassignOpts{
				UserID: bootstrapAdminUserID, ProjectID: bootstrapProjectID,
			}).ExtractErr())
			client = domainAdminClient(t, instance, false)
			refreshed := oauth1.Create(t.Context(), client, opts)
			refreshedToken, err := refreshed.ExtractToken()
			require.NoError(t, err)
			currentRoles, err := refreshed.ExtractRoles()
			require.NoError(t, err)
			var wantCurrentIDs, currentIDs []string
			for _, id := range effectiveIDs {
				if id != custom.ID {
					wantCurrentIDs = append(wantCurrentIDs, id)
				}
			}
			for _, role := range currentRoles {
				currentIDs = append(currentIDs, role.ID)
			}
			assert.ElementsMatch(t, wantCurrentIDs, currentIDs)
			require.NoError(t, oauth1.RevokeAccessToken(t.Context(), client, bootstrapAdminUserID, access.OAuthToken).ExtractErr())
			_, err = oauth1.Create(t.Context(), client, opts).ExtractToken()
			assert.Error(t, err)
			delegated.ProviderClient.SetToken(refreshedToken.ID)
			_, err = users.Get(t.Context(), delegated, bootstrapAdminUserID).Extract()
			assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
			_, err = oauth1.GetAccessToken(t.Context(), client, bootstrapAdminUserID, access.OAuthToken).Extract()
			assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
			secondRequest := requestOAuth1Token(t, client, consumer, method)
			secondAuthorization, err := oauth1.AuthorizeToken(t.Context(), client, secondRequest.OAuthToken,
				oauth1.AuthorizeTokenOpts{Roles: []oauth1.Role{{ID: adminRoleID}}}).Extract()
			require.NoError(t, err)
			secondAccess := exchangeOAuth1Token(t, client, consumer, secondRequest, secondAuthorization.OAuthVerifier, method)
			opts.OAuthToken, opts.OAuthTokenSecret = secondAccess.OAuthToken, secondAccess.OAuthTokenSecret
			secondIdentity, err := oauth1.Create(t.Context(), client, opts).ExtractToken()
			require.NoError(t, err)
			require.NoError(t, oauth1.DeleteConsumer(t.Context(), client, consumer.ID).ExtractErr())
			_, err = oauth1.Create(t.Context(), client, opts).ExtractToken()
			assert.Error(t, err)
			delegated.ProviderClient.SetToken(secondIdentity.ID)
			_, err = users.Get(t.Context(), delegated, bootstrapAdminUserID).Extract()
			assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
			require.NoError(t, roles.Delete(t.Context(), client, custom.ID).ExtractErr())
		})
	}
}
