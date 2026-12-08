package conformance

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type oauth2ScenarioResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func identityOAuth2ClientCredentials(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	unsigned := identityClientWithToken(identity, "")
	ctx := env.Ctx()
	credential, err := applicationcredentials.Create(ctx, identity, primary.UserID(), applicationcredentials.CreateOpts{
		Name: env.Name("oauth2-client"), Secret: "sscf-oauth2-application-secret",
		Roles: []applicationcredentials.Role{{Name: "member"}},
	}).Extract()
	require.NoError(t, err)
	env.Alias(credential.ID, "oauth2-application-credential")
	env.Cleanup("OAuth2 application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, identity, primary.UserID(), credential.ID).ExtractErr()
	})
	tokenURL := identity.ServiceURL("OS-OAUTH2", "token")
	issue := func(label string, form url.Values, basic bool, status int) oauth2ScenarioResponse {
		t.Helper()
		headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
		if basic {
			headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(credential.ID+":"+credential.Secret))
		}
		var body oauth2ScenarioResponse
		_, err := unsigned.Request(ctx, http.MethodPost, tokenURL, &gophercloud.RequestOpts{
			RawBody: strings.NewReader(form.Encode()), MoreHeaders: headers,
			JSONResponse: &body, OkCodes: []int{status},
		})
		require.NoError(t, err, "OAuth2 client credentials %s", label)
		if status == http.StatusOK {
			require.NotEmpty(t, body.AccessToken)
			env.Alias(body.AccessToken, "oauth2-"+label+"-token")
			assert.Equal(t, "Bearer", body.TokenType)
			assert.Positive(t, body.ExpiresIn)
			assert.Empty(t, body.Error)
		}
		return body
	}
	validate := func(issued oauth2ScenarioResponse) {
		t.Helper()
		result := tokens.Get(ctx, identity, issued.AccessToken)
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, credential.ProjectID, project.ID)
		assert.Equal(t, primary.ProjectID(), project.ID)
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, primary.UserID(), user.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		assert.ElementsMatch(t, credentialRoleNames(credential.Roles), tokenRoleNames(actualRoles))
		var body struct {
			Methods   []string  `json:"methods"`
			IssuedAt  time.Time `json:"issued_at"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.Equal(t, []string{"application_credential"}, body.Methods)
		assert.InDelta(t, float64(issued.ExpiresIn), body.ExpiresAt.Sub(body.IssuedAt).Seconds(), 1,
			"expires_in follows the configured Identity token lifetime")
	}
	validForm := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {credential.Secret},
		"scope": {"system:all ignored-project"}, "project_id": {env.Name("ignored-project")},
	}
	formToken := issue("form", validForm, false, http.StatusOK)
	validate(formToken)

	// Basic authentication takes precedence over the form credentials. Scope
	// fields leave the credential's original user, project, and roles intact.
	basicToken := issue("basic", url.Values{
		"grant_type": {"client_credentials"}, "client_id": {env.Name("ignored-client")},
		"client_secret": {"incorrect-form-secret"}, "scope": {"ignored-scope"},
	}, true, http.StatusOK)
	validate(basicToken)
	volumeClient := identityClientWithToken(primary.Volume(), basicToken.AccessToken)
	pages, err := volumes.List(volumeClient, volumes.ListOpts{Name: env.Name("absent-oauth2-volume")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)

	badSecret := issue("bad-secret", url.Values{
		"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {"incorrect-secret"},
	}, false, http.StatusUnauthorized)
	assert.Equal(t, "invalid_client", badSecret.Error)
	assert.NotEmpty(t, badSecret.ErrorDescription)
	missingGrant := issue("missing-grant", url.Values{}, false, http.StatusBadRequest)
	assert.Equal(t, "invalid_request", missingGrant.Error)
	assert.Equal(t, "The parameter grant_type is required.", missingGrant.ErrorDescription)

	require.NoError(t, applicationcredentials.Delete(ctx, identity, primary.UserID(), credential.ID).ExtractErr())
	for _, issued := range []oauth2ScenarioResponse{formToken, basicToken} {
		err = tokens.Get(ctx, identity, issued.AccessToken).Err
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	revoked := issue("revoked-client", validForm, false, http.StatusNotFound)
	assert.Equal(t, "other_error", revoked.Error)
	assert.Equal(t, "An unknown error occurred and failed to get an OAuth2.0 access token.", revoked.ErrorDescription)
}
