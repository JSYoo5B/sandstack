package conformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mfaReceiptHeader = "Openstack-Auth-Receipt"

type mfaScenarioReceipt struct {
	Receipt struct {
		Methods []string `json:"methods"`
		User    struct {
			ID     string `json:"id"`
			Domain struct {
				ID string `json:"id"`
			} `json:"domain"`
		} `json:"user"`
		IssuedAt  time.Time `json:"issued_at"`
		ExpiresAt time.Time `json:"expires_at"`
	} `json:"receipt"`
	RequiredMethods [][]string `json:"required_auth_methods"`
}

func identityMFAReceipts(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	projectA := fixture.project(t, "mfa-project-a", "")
	projectB := fixture.project(t, "mfa-project-b", "")
	userID := fixture.user(t, "mfa-user")
	otherUser := fixture.user(t, "mfa-other-user")
	for _, project := range []string{projectA, projectB} {
		require.NoError(t, roles.Assign(ctx, admin, fixture.memberID,
			roles.AssignOpts{UserID: userID, ProjectID: project}).ExtractErr())
	}
	seedToken, err := fixture.token("mfa-seed", userID, tokens.Scope{ProjectID: projectA})
	require.NoError(t, err)
	seedClient := identityClientWithToken(admin, seedToken)
	credential, err := applicationcredentials.Create(ctx, seedClient, userID, applicationcredentials.CreateOpts{
		Name: env.Name("mfa-application-credential"), Secret: "sscf-mfa-application-secret",
		Roles: []applicationcredentials.Role{{Name: "reader"}},
	}).Extract()
	require.NoError(t, err)
	env.Alias(credential.ID, "mfa-application-credential")
	env.Cleanup("MFA application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, seedClient, userID, credential.ID).ExtractErr()
	})
	setRules := func(rules [][]string, enabled bool) {
		t.Helper()
		_, err := users.Update(ctx, admin, userID, users.UpdateOpts{Options: map[users.Option]any{
			users.MultiFactorAuthRules: rules, users.MultiFactorAuthEnabled: enabled,
		}}).Extract()
		require.NoError(t, err)
	}
	password := func(id string) map[string]any {
		return map[string]any{"user": map[string]any{"id": id, "password": grantScenarioPassword}}
	}
	projectScope := func(project string) map[string]any {
		return map[string]any{"project": map[string]any{"id": project}}
	}
	unsigned := identityClientWithToken(admin, "")
	authenticate := func(
		label string, methods []string, proofs map[string]any,
		scope map[string]any, receipt string, status int,
	) (http.Header, map[string]any) {
		t.Helper()
		identity := map[string]any{"methods": methods}
		for name, proof := range proofs {
			identity[name] = proof
		}
		auth := map[string]any{"identity": identity}
		if scope != nil {
			auth["scope"] = scope
		}
		headers := map[string]string{}
		if receipt != "" {
			headers[mfaReceiptHeader] = receipt
		}
		var body map[string]any
		response, err := unsigned.Post(ctx, admin.ServiceURL("auth", "tokens"),
			map[string]any{"auth": auth}, &body,
			&gophercloud.RequestOpts{OkCodes: []int{status}, MoreHeaders: headers})
		require.NoError(t, err, "MFA authentication %s", label)
		if id := response.Header.Get(mfaReceiptHeader); id != "" {
			env.Alias(id, "mfa-"+label+"-receipt")
		}
		if id := response.Header.Get("X-Subject-Token"); id != "" {
			env.Alias(id, "mfa-"+label+"-token")
		}
		if status == http.StatusCreated {
			assert.Empty(t, response.Header.Get(mfaReceiptHeader))
		}
		return response.Header, body
	}
	checkReceipt := func(headers http.Header, body map[string]any) mfaScenarioReceipt {
		t.Helper()
		require.NotEmpty(t, headers.Get(mfaReceiptHeader))
		assert.Empty(t, headers.Get("WWW-Authenticate"))
		assert.Empty(t, headers.Get("X-Subject-Token"))
		assert.NotContains(t, body, "error")
		assert.Len(t, body, 2)
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		var receipt mfaScenarioReceipt
		require.NoError(t, json.Unmarshal(encoded, &receipt))
		assert.Equal(t, []string{"password"}, receipt.Receipt.Methods)
		assert.Equal(t, userID, receipt.Receipt.User.ID)
		assert.Equal(t, fixture.domain, receipt.Receipt.User.Domain.ID)
		assert.InDelta(t, 300, receipt.Receipt.ExpiresAt.Sub(receipt.Receipt.IssuedAt).Seconds(), 1,
			"receipt expiry and issuance use whole-second timestamps")
		require.Len(t, receipt.RequiredMethods, 1)
		assert.ElementsMatch(t, []string{"password", "application_credential"}, receipt.RequiredMethods[0])
		return receipt
	}
	checkOrdinaryError := func(headers http.Header, body map[string]any) {
		t.Helper()
		assert.Empty(t, headers.Get(mfaReceiptHeader))
		assert.Empty(t, headers.Get("X-Subject-Token"))
		assert.Contains(t, body, "error")
		assert.NotContains(t, body, "receipt")
	}
	checkToken := func(tokenID, project string, methods, expectedRoles []string) {
		t.Helper()
		require.NotEmpty(t, tokenID)
		result := tokens.Get(ctx, admin, tokenID)
		selectedProject, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, project, selectedProject.ID)
		actualRoles, err := result.ExtractRoles()
		require.NoError(t, err)
		assert.ElementsMatch(t, expectedRoles, tokenRoleNames(actualRoles))
		var body struct {
			Methods []string `json:"methods"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.ElementsMatch(t, methods, body.Methods)
	}

	setRules([][]string{{"password", "application_credential"}}, true)
	require.NoError(t, tokens.Get(ctx, admin, seedToken).Err, "existing tokens do not re-evaluate MFA rules")
	headers, body := authenticate("password", []string{"password"},
		map[string]any{"password": password(userID)}, projectScope(projectB), "", http.StatusUnauthorized)
	firstReceipt := headers.Get(mfaReceiptHeader)
	first := checkReceipt(headers, body)
	headers, body = authenticate("fresh-password", []string{"password"},
		map[string]any{"password": password(userID)}, projectScope(projectB), firstReceipt, http.StatusUnauthorized)
	checkReceipt(headers, body)
	assert.NotEqual(t, firstReceipt, headers.Get(mfaReceiptHeader), "insufficient authentication issues a fresh reusable receipt")
	var refreshed mfaScenarioReceipt
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &refreshed))
	assert.False(t, refreshed.Receipt.IssuedAt.Before(first.Receipt.IssuedAt))

	for _, label := range []string{"completed", "reused"} {
		headers, _ := authenticate(label, []string{"application_credential"}, map[string]any{
			"application_credential": map[string]any{"id": credential.ID, "secret": credential.Secret},
		}, nil, firstReceipt, http.StatusCreated)
		checkToken(headers.Get("X-Subject-Token"), projectA, []string{"password", "application_credential"}, []string{"reader"})
	}
	headers, body = authenticate("receipt-only", []string{}, nil, nil, firstReceipt, http.StatusUnauthorized)
	checkOrdinaryError(headers, body)
	headers, body = authenticate("unknown-receipt", []string{"password"},
		map[string]any{"password": password(userID)}, projectScope(projectA), env.Name("missing-receipt"), http.StatusUnauthorized)
	checkOrdinaryError(headers, body)
	headers, body = authenticate("wrong-user", []string{"password"},
		map[string]any{"password": password(otherUser)}, nil, firstReceipt, http.StatusUnauthorized)
	checkOrdinaryError(headers, body)

	// The OAuth2 adapter returns a flat OAuth error for the same insufficient
	// application-credential proof and does not expose an Identity receipt.
	var oauthError oauth2ScenarioResponse
	response, err := unsigned.Request(ctx, http.MethodPost, admin.ServiceURL("OS-OAUTH2", "token"), &gophercloud.RequestOpts{
		RawBody: strings.NewReader(url.Values{
			"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {credential.Secret},
		}.Encode()),
		MoreHeaders:  map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		JSONResponse: &oauthError, OkCodes: []int{http.StatusUnauthorized},
	})
	require.NoError(t, err)
	assert.Equal(t, "invalid_client", oauthError.Error)
	assert.Contains(t, oauthError.ErrorDescription, "Insufficient auth methods received for "+userID)
	assert.Empty(t, response.Header.Get(mfaReceiptHeader))
	assert.Empty(t, response.Header.Get("X-Subject-Token"))

	var oauthCompleted oauth2ScenarioResponse
	response, err = unsigned.Request(ctx, http.MethodPost, admin.ServiceURL("OS-OAUTH2", "token"), &gophercloud.RequestOpts{
		RawBody: strings.NewReader(url.Values{
			"grant_type": {"client_credentials"}, "client_id": {credential.ID}, "client_secret": {credential.Secret},
		}.Encode()),
		MoreHeaders: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded", mfaReceiptHeader: firstReceipt,
		},
		JSONResponse: &oauthCompleted, OkCodes: []int{http.StatusOK},
	})
	require.NoError(t, err)
	require.NotEmpty(t, oauthCompleted.AccessToken)
	env.Alias(oauthCompleted.AccessToken, "mfa-oauth2-completed-token")
	assert.Equal(t, "Bearer", oauthCompleted.TokenType)
	assert.Positive(t, oauthCompleted.ExpiresIn)
	assert.Empty(t, oauthCompleted.Error)
	assert.Empty(t, response.Header.Get(mfaReceiptHeader))
	assert.Empty(t, response.Header.Get("X-Subject-Token"))
	checkToken(oauthCompleted.AccessToken, projectA, []string{"password", "application_credential"}, []string{"reader"})

	setRules([][]string{{"password", "token"}}, true)
	headers, _ = authenticate("two-proofs", []string{"password", "token", "password"}, map[string]any{
		"password": password(userID), "token": map[string]any{"id": seedToken},
	}, projectScope(projectA), "", http.StatusCreated)
	checkToken(headers.Get("X-Subject-Token"), projectA, []string{"password", "token"}, []string{"member", "reader"})
	setRules([][]string{{"not_loaded_method"}, {"totp"}}, true)
	headers, _ = authenticate("inactive-rules", []string{"password"},
		map[string]any{"password": password(userID)}, projectScope(projectA), "", http.StatusCreated)
	checkToken(headers.Get("X-Subject-Token"), projectA, []string{"password"}, []string{"member", "reader"})
	setRules([][]string{{"password", "application_credential"}}, false)
	headers, _ = authenticate("disabled-rules", []string{"password"},
		map[string]any{"password": password(userID)}, projectScope(projectA), "", http.StatusCreated)
	checkToken(headers.Get("X-Subject-Token"), projectA, []string{"password"}, []string{"member", "reader"})
}
