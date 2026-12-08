package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/oauth1"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityOAuth1Delegation(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	projectID := fixture.project(t, "oauth1", "")
	userID := fixture.user(t, "oauth1-authorizer")
	grant := roles.AssignOpts{UserID: userID, ProjectID: projectID}
	require.NoError(t, roles.Assign(ctx, admin, fixture.adminID, grant).ExtractErr())

	var delegatedRoles []*roles.Role
	for _, suffix := range []string{"oauth1-first", "oauth1-second"} {
		role, err := roles.Create(ctx, admin, roles.CreateOpts{Name: env.Name(suffix)}).Extract()
		require.NoError(t, err)
		env.Alias(role.ID, suffix+"-role")
		env.Cleanup("OAuth1 role "+role.ID, func(ctx context.Context) error {
			return roles.Delete(ctx, admin, role.ID).ExtractErr()
		})
		require.NoError(t, roles.Assign(ctx, admin, role.ID, grant).ExtractErr())
		delegatedRoles = append(delegatedRoles, role)
	}
	authorizerToken, err := fixture.token("oauth1-authorizer", userID, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	authorizer := identityClientWithToken(admin, authorizerToken)
	unsigned := identityClientWithToken(admin, "")

	consumer, err := oauth1.CreateConsumer(ctx, admin,
		oauth1.CreateConsumerOpts{Description: "OAuth1 delegation scenario"}).Extract()
	require.NoError(t, err)
	env.Alias(consumer.ID, "delegation-consumer")
	env.Alias(consumer.Secret, "delegation-consumer-secret")
	env.Cleanup("OAuth1 delegation consumer", func(ctx context.Context) error {
		return oauth1.DeleteConsumer(ctx, admin, consumer.ID).ExtractErr()
	})
	requestOptions := oauth1.RequestTokenOpts{
		OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
		OAuthSignatureMethod: oauth1.HMACSHA1, RequestedProjectID: projectID,
	}
	badSignature := requestOptions
	badSignature.OAuthConsumerSecret = "incorrect-consumer-secret"
	_, err = oauth1.RequestToken(ctx, unsigned, badSignature).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	mintAccess := func(label string, proof *gophercloud.ServiceClient, selection []oauth1.Role) *oauth1.Token {
		t.Helper()
		request, err := oauth1.RequestToken(ctx, unsigned, requestOptions).Extract()
		require.NoError(t, err)
		require.NotEmpty(t, request.OAuthToken)
		require.NotEmpty(t, request.OAuthTokenSecret)
		env.Alias(request.OAuthToken, label+"-request")
		env.Alias(request.OAuthTokenSecret, label+"-request-secret")
		_, err = oauth1.AuthorizeToken(ctx, env.Primary().Identity(), request.OAuthToken,
			oauth1.AuthorizeTokenOpts{Roles: selection}).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
		authorized, err := oauth1.AuthorizeToken(ctx, proof, request.OAuthToken,
			oauth1.AuthorizeTokenOpts{Roles: selection}).Extract()
		require.NoError(t, err)
		require.Len(t, authorized.OAuthVerifier, 8)
		env.Alias(authorized.OAuthVerifier, label+"-verifier")
		exchange := oauth1.CreateAccessTokenOpts{
			OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
			OAuthToken: request.OAuthToken, OAuthTokenSecret: request.OAuthTokenSecret,
			OAuthVerifier: authorized.OAuthVerifier, OAuthSignatureMethod: oauth1.HMACSHA1,
		}
		access, err := oauth1.CreateAccessToken(ctx, unsigned, exchange).Extract()
		require.NoError(t, err)
		require.NotEmpty(t, access.OAuthToken)
		require.NotEmpty(t, access.OAuthTokenSecret)
		env.Alias(access.OAuthToken, label+"-access")
		env.Alias(access.OAuthTokenSecret, label+"-access-secret")
		env.Cleanup("OAuth1 access token "+label, func(ctx context.Context) error {
			return oauth1.RevokeAccessToken(ctx, admin, userID, access.OAuthToken).ExtractErr()
		})
		_, err = oauth1.CreateAccessToken(ctx, unsigned, exchange).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
		return access
	}
	access := mintAccess("first", authorizer, []oauth1.Role{
		{ID: delegatedRoles[0].ID}, {Name: delegatedRoles[1].Name},
	})

	readResult := oauth1.GetAccessToken(ctx, admin, userID, access.OAuthToken)
	read, err := readResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, consumer.ID, read.ConsumerID)
	assert.Equal(t, userID, read.AuthorizingUserID)
	assert.Equal(t, projectID, read.ProjectID)
	var readBody struct {
		AccessToken map[string]any `json:"access_token"`
	}
	require.NoError(t, readResult.ExtractInto(&readBody))
	assert.NotContains(t, readBody.AccessToken, "access_secret")
	assert.NotContains(t, readBody.AccessToken, "role_ids")
	assert.Equal(t, map[string]any{
		"self":  admin.ServiceURL("users", userID, "OS-OAUTH1", "access_tokens", access.OAuthToken),
		"roles": admin.ServiceURL("users", userID, "OS-OAUTH1", "access_tokens", access.OAuthToken, "roles"),
	}, readBody.AccessToken["links"])
	pages, err := oauth1.ListAccessTokens(admin, userID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := oauth1.ExtractAccessTokens(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, access.OAuthToken, listed[0].ID)
	pages, err = oauth1.ListAccessTokenRoles(admin, userID, access.OAuthToken).AllPages(ctx)
	require.NoError(t, err)
	savedRoles, err := oauth1.ExtractAccessTokenRoles(pages)
	require.NoError(t, err)
	var savedIDs []string
	for _, role := range savedRoles {
		savedIDs = append(savedIDs, role.ID)
	}
	assert.ElementsMatch(t, []string{delegatedRoles[0].ID, delegatedRoles[1].ID}, savedIDs)
	selectedRole, err := oauth1.GetAccessTokenRole(ctx, admin, userID, access.OAuthToken, delegatedRoles[1].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, delegatedRoles[1].Name, selectedRole.Name)

	authenticate := func(label string, access *oauth1.Token, expectedRoles []string) string {
		t.Helper()
		result := oauth1.Create(ctx, unsigned, oauth1.AuthOptions{
			OAuthConsumerKey: consumer.ID, OAuthConsumerSecret: consumer.Secret,
			OAuthToken: access.OAuthToken, OAuthTokenSecret: access.OAuthTokenSecret,
			OAuthSignatureMethod: oauth1.HMACSHA1,
		})
		require.NoError(t, result.Err)
		id, err := result.ExtractTokenID()
		require.NoError(t, err)
		env.Alias(id, label+"-identity-token")
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, projectID, project.ID)
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, userID, user.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		var actualIDs []string
		for _, role := range actualRoles {
			actualIDs = append(actualIDs, role.ID)
		}
		assert.ElementsMatch(t, expectedRoles, actualIDs)
		var extension oauth1.TokenExt
		require.NoError(t, result.ExtractInto(&extension))
		assert.Equal(t, consumer.ID, extension.OAuth1.ConsumerID)
		assert.Equal(t, access.OAuthToken, extension.OAuth1.AccessTokenID)
		return id
	}
	authenticate("first", access, []string{delegatedRoles[0].ID, delegatedRoles[1].ID})
	require.NoError(t, roles.Unassign(ctx, admin, delegatedRoles[1].ID, roles.UnassignOpts(grant)).ExtractErr())
	attenuated := authenticate("attenuated", access, []string{delegatedRoles[0].ID})
	require.NoError(t, oauth1.RevokeAccessToken(ctx, admin, userID, access.OAuthToken).ExtractErr())
	_, err = oauth1.GetAccessToken(ctx, admin, userID, access.OAuthToken).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = tokens.Get(ctx, admin, attenuated).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	// A fresh authorizer proof reflects the remaining project assignments.
	authorizerToken, err = fixture.token("oauth1-refreshed-authorizer", userID, tokens.Scope{ProjectID: projectID})
	require.NoError(t, err)
	second := mintAccess("second", identityClientWithToken(admin, authorizerToken),
		[]oauth1.Role{{ID: delegatedRoles[0].ID}})
	derived := authenticate("second", second, []string{delegatedRoles[0].ID})
	require.NoError(t, oauth1.DeleteConsumer(ctx, admin, consumer.ID).ExtractErr())
	_, err = oauth1.GetAccessToken(ctx, admin, userID, second.OAuthToken).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = tokens.Get(ctx, admin, derived).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
