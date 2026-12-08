package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mfaReceiptHeader = "Openstack-Auth-Receipt"

func createMFAUser(t *testing.T, instance *httptest.Server, admin *gophercloud.ServiceClient, name string) (*users.User, *gophercloud.ProviderClient) {
	t.Helper()
	user, err := users.Create(t.Context(), admin, users.CreateOpts{Name: name, DomainID: "default", Password: grantUserPassword}).Extract()
	require.NoError(t, err)
	require.NoError(t, roles.Assign(t.Context(), admin, memberRoleID, roles.AssignOpts{UserID: user.ID, ProjectID: bootstrapProjectID}).ExtractErr())
	seed, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, UserID: user.ID, Password: grantUserPassword, Scope: &gophercloud.AuthScope{ProjectID: bootstrapProjectID},
	})
	require.NoError(t, err)
	return user, seed
}

func mfaFixture(t *testing.T) (*httptest.Server, *gophercloud.ServiceClient, *users.User, *gophercloud.ProviderClient) {
	t.Helper()
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	user, seed := createMFAUser(t, instance, admin, "mfa-user")
	return instance, admin, user, seed
}

func mfaPasswordBody(userID, password string) string {
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},"scope":{"project":{"id":%q}}}}`, userID, password, bootstrapProjectID)
}

func mfaTokenBody(tokenID string) string {
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},"scope":{"project":{"id":%q}}}}`, tokenID, bootstrapProjectID)
}

func setMFARules(t *testing.T, admin *gophercloud.ServiceClient, userID string, rules [][]string) {
	t.Helper()
	_, err := users.Update(t.Context(), admin, userID, users.UpdateOpts{Options: map[users.Option]any{users.MultiFactorAuthRules: rules}}).Extract()
	require.NoError(t, err)
}

type wireMFAReceipt struct {
	Methods []string `json:"methods"`
	User    struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Domain struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"domain"`
	} `json:"user"`
	IssuedAt  string `json:"issued_at"`
	ExpiresAt string `json:"expires_at"`
}

func requireMFAReceipt(t *testing.T, status int, headers http.Header, body []byte, user *users.User, methods, rule []string, before time.Time) (string, wireMFAReceipt) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	requireJSON(t, headers)
	require.NotEmpty(t, headers.Get(mfaReceiptHeader))
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	assert.Empty(t, headers.Get("X-Subject-Token"))
	var result struct {
		Receipt  wireMFAReceipt `json:"receipt"`
		Required [][]string     `json:"required_auth_methods"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	assert.ElementsMatch(t, methods, result.Receipt.Methods)
	require.Len(t, result.Required, 1)
	assert.ElementsMatch(t, rule, result.Required[0])
	assert.Equal(t, user.ID, result.Receipt.User.ID)
	assert.Equal(t, user.Name, result.Receipt.User.Name)
	assert.Equal(t, "default", result.Receipt.User.Domain.ID)
	assert.Equal(t, "Default", result.Receipt.User.Domain.Name)
	issued, err := time.Parse(time.RFC3339Nano, result.Receipt.IssuedAt)
	require.NoError(t, err)
	expires, err := time.Parse(time.RFC3339Nano, result.Receipt.ExpiresAt)
	require.NoError(t, err)
	after := time.Now().UTC()
	assert.False(t, issued.Before(before.UTC().Truncate(time.Second)))
	assert.False(t, issued.After(after))
	assert.False(t, expires.Before(before.UTC().Add(300*time.Second).Truncate(time.Second)))
	assert.False(t, expires.After(after.Add(300*time.Second)))
	return headers.Get(mfaReceiptHeader), result.Receipt
}

func requireMFAToken(t *testing.T, status int, headers http.Header, body []byte, userID string, methods []string) (string, map[string]any) {
	t.Helper()
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	require.NotEmpty(t, headers.Get("X-Subject-Token"))
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	var response struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, userID, response.Token["user"].(map[string]any)["id"])
	expected := make([]any, len(methods))
	for index, method := range methods {
		expected[index] = method
	}
	assert.ElementsMatch(t, expected, response.Token["methods"])
	return headers.Get("X-Subject-Token"), response.Token
}

func assertMFAUnauthorized(t *testing.T, status int, body []byte, message string) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{"code": 401, "title": "Unauthorized", "message": message}), string(body))
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 auth/core.py and
// api/_shared/authentication.py require live proof before validating receipts.
func TestIdentityMFARequiresFreshProofAndIssuesReceipts(t *testing.T) {
	instance, admin, user, seed := mfaFixture(t)
	other, otherSeed := createMFAUser(t, instance, admin, "other-mfa-user")
	baseline := tokens.Get(t.Context(), admin, seed.Token())
	require.NoError(t, baseline.Err)
	setMFARules(t, admin, user.ID, [][]string{{"password", "token"}})
	existing := tokens.Get(t.Context(), admin, seed.Token())
	require.NoError(t, existing.Err)
	assert.Equal(t, baseline.Body, existing.Body)
	before := time.Now().UTC()
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), nil)
	receipt, first := requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "token"}, before)
	// A receipt is reusable metadata, not a substitute for a fresh proof.
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, `{"auth":{"identity":{"methods":[]}}}`,
		map[string]string{mfaReceiptHeader: receipt})
	assertMFAUnauthorized(t, status, body, "User not found by auth plugin; authentication failed")
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	// Receipt timestamps have second precision. Cross one bounded clock
	// boundary so renewed expiry must advance without waiting for expiration.
	firstIssued, err := time.Parse(time.RFC3339Nano, first.IssuedAt)
	require.NoError(t, err)
	if wait := time.Until(firstIssued.Add(time.Second)); wait > 0 {
		require.LessOrEqual(t, wait, time.Second)
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	before = time.Now().UTC()
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword),
		map[string]string{mfaReceiptHeader: receipt})
	renewed, second := requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "token"}, before)
	assert.NotEqual(t, receipt, renewed)
	firstExpiry, err := time.Parse(time.RFC3339Nano, first.ExpiresAt)
	require.NoError(t, err)
	secondExpiry, err := time.Parse(time.RFC3339Nano, second.ExpiresAt)
	require.NoError(t, err)
	assert.True(t, secondExpiry.After(firstExpiry))
	var issuedIDs []string
	for range 2 {
		status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaTokenBody(seed.Token()), map[string]string{mfaReceiptHeader: receipt})
		issuedID, token := requireMFAToken(t, status, headers, body, user.ID, []string{"password", "token"})
		issuedIDs = append(issuedIDs, issuedID)
		expires, err := time.Parse(time.RFC3339Nano, token["expires_at"].(string))
		require.NoError(t, err)
		assert.True(t, expires.After(firstExpiry))
	}
	assert.NotEqual(t, issuedIDs[0], issuedIDs[1])
	// The prior token contributes its proved password method even without a receipt.
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaTokenBody(seed.Token()), nil)
	requireMFAToken(t, status, headers, body, user.ID, []string{"password", "token"})
	multi := fmt.Sprintf(`{"auth":{"identity":{"methods":["password","token"],"password":{"user":{"id":%q,"password":%q}},"token":{"id":%q}},"scope":{"project":{"id":%q}}}}`, user.ID, grantUserPassword, seed.Token(), bootstrapProjectID)
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, multi, nil)
	requireMFAToken(t, status, headers, body, user.ID, []string{"password", "token"})
	mismatch := fmt.Sprintf(`{"auth":{"identity":{"methods":["password","token"],"password":{"user":{"id":%q,"password":%q}},"token":{"id":%q}},"scope":{"project":{"id":%q}}}}`, user.ID, grantUserPassword, otherSeed.Token(), bootstrapProjectID)
	status, _, body = request(t, instance, http.MethodPost, tokensPath, mismatch, nil)
	assertMFAUnauthorized(t, status, body, fmt.Sprintf("Unable to reconcile identity attribute user_id as it has conflicting values %s and %s", other.ID, user.ID))
	status, _, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(other.ID, grantUserPassword), map[string]string{mfaReceiptHeader: receipt})
	assertMFAUnauthorized(t, status, body, fmt.Sprintf("AuthContext user_id: %s does not match user_id for supplied auth receipt: %s", other.ID, user.ID))
	invalid := "invalid-receipt"
	badStatus, _, badBody := request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, "wrong"), nil)
	status, _, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, "wrong"), map[string]string{mfaReceiptHeader: invalid})
	require.Equal(t, http.StatusUnauthorized, badStatus)
	assert.Equal(t, badStatus, status)
	assert.JSONEq(t, string(badBody), string(body))
	_, err = users.Update(t.Context(), admin, user.ID, users.UpdateOpts{Options: map[users.Option]any{users.MultiFactorAuthEnabled: false}}).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), map[string]string{mfaReceiptHeader: invalid})
	assertMFAUnauthorized(t, status, body, "Could not find auth receipt: invalid-receipt.")
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), nil)
	requireMFAToken(t, status, headers, body, user.ID, []string{"password"})
	_, err = users.Update(t.Context(), admin, user.ID, users.UpdateOpts{Options: map[users.Option]any{
		users.MultiFactorAuthEnabled: true, users.MultiFactorAuthRules: [][]string{{"password", "totp"}},
	}}).Extract()
	require.NoError(t, err)
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), nil)
	requireMFAToken(t, status, headers, body, user.ID, []string{"password"})
}

func TestIdentityMFAReceiptsSurviveCredentialChangesButResetClearsThem(t *testing.T) {
	instance, admin, user, seed := mfaFixture(t)
	setMFARules(t, admin, user.ID, [][]string{{"password", "token"}})
	before := time.Now().UTC()
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), nil)
	receipt, _ := requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "token"}, before)
	require.NoError(t, tokens.Revoke(t.Context(), admin, seed.Token()).Err)
	before = time.Now().UTC()
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), map[string]string{mfaReceiptHeader: receipt})
	requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "token"}, before)
	const changedPassword = "changed-mfa-password%2F+"
	_, err := users.Update(t.Context(), admin, user.ID, users.UpdateOpts{Password: changedPassword}).Extract()
	require.NoError(t, err)
	before = time.Now().UTC()
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, changedPassword), map[string]string{mfaReceiptHeader: receipt})
	requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "token"}, before)
	// Reset recreates this fixture user with the same ID/password, isolating
	// receipt invalidation from failures caused by deleting a runtime user.
	fixture := authenticate(t, instance)
	fixtureUserID := tokenUserID(t, fixture)
	fixtureUser, err := users.Get(t.Context(), admin, fixtureUserID).Extract()
	require.NoError(t, err)
	setMFARules(t, admin, fixtureUserID, [][]string{{"password", "token"}})
	fixturePassword := fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}}}}`, fixtureUserID, password)
	before = time.Now().UTC()
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, fixturePassword, nil)
	fixtureReceipt, _ := requireMFAReceipt(t, status, headers, body, fixtureUser, []string{"password"}, []string{"password", "token"}, before)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, tokensPath, fixturePassword, map[string]string{mfaReceiptHeader: fixtureReceipt})
	assertMFAUnauthorized(t, status, body, "Could not find auth receipt: "+fixtureReceipt+".")
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, fixturePassword, nil)
	requireMFAToken(t, status, headers, body, fixtureUserID, []string{"password"})
}

func TestIdentityMFAApplicationCredentialReceiptContextAndOAuth2(t *testing.T) {
	instance, admin, user, seed := mfaFixture(t)
	actor := identityClient(t, seed, instance.URL)
	expiresAt := time.Now().UTC().Add(20 * time.Minute).Truncate(time.Second)
	credential, err := applicationcredentials.Create(t.Context(), actor, user.ID, applicationcredentials.CreateOpts{
		Name: "mfa-attenuated", Secret: "mfa-credential-secret", Roles: []applicationcredentials.Role{{Name: "reader"}}, ExpiresAt: &expiresAt,
	}).Extract()
	require.NoError(t, err)
	setMFARules(t, admin, user.ID, [][]string{{"password", "application_credential"}})
	before := time.Now().UTC()
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), nil)
	passwordReceipt, receipt := requireMFAReceipt(t, status, headers, body, user, []string{"password"}, []string{"password", "application_credential"}, before)
	credentialBody := fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],"application_credential":{"id":%q,"secret":%q}}}}`, credential.ID, credential.Secret)
	before = time.Now().UTC()
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, credentialBody, nil)
	credentialReceipt, _ := requireMFAReceipt(t, status, headers, body, user, []string{"application_credential"}, []string{"password", "application_credential"}, before)
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, credentialBody, map[string]string{mfaReceiptHeader: passwordReceipt})
	issued, token := requireMFAToken(t, status, headers, body, user.ID, []string{"password", "application_credential"})
	assert.Equal(t, credential.ProjectID, token["project"].(map[string]any)["id"])
	var roleIDs []any
	for _, role := range credential.Roles {
		roleIDs = append(roleIDs, map[string]any{"id": role.ID, "name": role.Name})
	}
	assert.ElementsMatch(t, roleIDs, token["roles"])
	proof := token["application_credential"].(map[string]any)
	assert.Equal(t, credential.ID, proof["id"])
	assert.Equal(t, true, proof["restricted"])
	actualExpiry, err := time.Parse(time.RFC3339Nano, token["expires_at"].(string))
	require.NoError(t, err)
	receiptExpiry, err := time.Parse(time.RFC3339Nano, receipt.ExpiresAt)
	require.NoError(t, err)
	assert.Equal(t, expiresAt, actualExpiry)
	assert.True(t, actualExpiry.After(receiptExpiry))
	delegated := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{TokenID: issued}, Endpoint: actor.Endpoint}
	_, err = applicationcredentials.Create(t.Context(), delegated, user.ID, applicationcredentials.CreateOpts{Name: "forbidden-child"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	// A receipt adds method names only; it cannot recreate missing credential context.
	status, headers, body = request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, grantUserPassword), map[string]string{mfaReceiptHeader: credentialReceipt})
	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	assert.Empty(t, headers.Get("X-Subject-Token"))
	unlistedCredential := func(payload any, password string) string {
		return federationWireJSON(t, "auth", map[string]any{
			"identity": map[string]any{
				"methods":                []string{"password"},
				"password":               map[string]any{"user": map[string]any{"id": user.ID, "password": password}},
				"application_credential": payload,
			},
			"scope": map[string]any{"project": map[string]any{"id": bootstrapProjectID}},
		})
	}
	t.Run("unlisted credential ID binds without secret authentication", func(t *testing.T) {
		status, headers, body := request(t, instance, http.MethodPost, tokensPath,
			unlistedCredential(map[string]any{"id": credential.ID, "secret": "ignored-wrong-secret"}, grantUserPassword),
			map[string]string{mfaReceiptHeader: credentialReceipt})
		_, current := requireMFAToken(t, status, headers, body, user.ID, []string{"password", "application_credential"})
		assert.Equal(t, bootstrapProjectID, current["project"].(map[string]any)["id"])
		assert.ElementsMatch(t, roleIDs, current["roles"])
		assert.Equal(t, credential.ID, current["application_credential"].(map[string]any)["id"])
		expires, err := time.Parse(time.RFC3339Nano, current["expires_at"].(string))
		require.NoError(t, err)
		assert.Equal(t, expiresAt, expires)
	})
	t.Run("unlisted null ID leaves credential projection absent", func(t *testing.T) {
		status, headers, body := request(t, instance, http.MethodPost, tokensPath,
			unlistedCredential(map[string]any{"id": nil, "secret": "ignored"}, grantUserPassword),
			map[string]string{mfaReceiptHeader: credentialReceipt})
		_, current := requireMFAToken(t, status, headers, body, user.ID, []string{"password", "application_credential"})
		assert.NotContains(t, current, "application_credential")
		assert.ElementsMatch(t, []any{
			map[string]any{"id": memberRoleID, "name": "member"},
			map[string]any{"id": readerRoleID, "name": "reader"},
		}, current["roles"])
	})
	for _, test := range []struct {
		name    string
		payload any
		status  int
	}{
		{"empty ID looked up after MFA", map[string]any{"id": ""}, http.StatusNotFound},
		{"missing ID", map[string]any{}, http.StatusInternalServerError},
		{"nonobject payload", true, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tokensPath,
				unlistedCredential(test.payload, grantUserPassword), map[string]string{mfaReceiptHeader: credentialReceipt})
			require.Equal(t, test.status, status, "%s", body)
			assert.Empty(t, headers.Get(mfaReceiptHeader))
			assert.Empty(t, headers.Get("X-Subject-Token"))
		})
	}
	badStatus, _, badBody := request(t, instance, http.MethodPost, tokensPath, mfaPasswordBody(user.ID, "wrong"), nil)
	status, _, body = request(t, instance, http.MethodPost, tokensPath,
		unlistedCredential(true, "wrong"), map[string]string{mfaReceiptHeader: credentialReceipt})
	require.Equal(t, http.StatusUnauthorized, badStatus)
	assert.Equal(t, badStatus, status)
	assert.JSONEq(t, string(badBody), string(body))
	status, _, body = request(t, instance, http.MethodPost, tokensPath,
		unlistedCredential(map[string]any{}, grantUserPassword), map[string]string{mfaReceiptHeader: "invalid-receipt"})
	assertMFAUnauthorized(t, status, body, "Could not find auth receipt: invalid-receipt.")
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	assertOAuth2Error(t, instance, status, headers, body, http.StatusUnauthorized, "invalid_client",
		"Insufficient auth methods received for "+user.ID+". Auth Methods Provided: [application_credential].")
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	assert.Empty(t, headers.Get("X-Subject-Token"))
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", mfaReceiptHeader: passwordReceipt})
	oauthBearer := requireOAuth2Success(t, status, headers, body)
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	introspected := tokens.Get(t.Context(), admin, oauthBearer)
	require.NoError(t, introspected.Err)
	var oauthProjection struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, introspected.Result.ExtractInto(&oauthProjection))
	assert.ElementsMatch(t, []any{"password", "application_credential"}, oauthProjection.Token["methods"])
	assert.ElementsMatch(t, roleIDs, oauthProjection.Token["roles"])
	assert.Equal(t, credential.ProjectID, oauthProjection.Token["project"].(map[string]any)["id"])
	assert.Equal(t, credential.ID, oauthProjection.Token["application_credential"].(map[string]any)["id"])
	oauthToken, err := introspected.ExtractToken()
	require.NoError(t, err)
	assert.Equal(t, expiresAt, oauthToken.ExpiresAt)
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", mfaReceiptHeader: "unknown-mfa-receipt"})
	assertOAuth2Error(t, instance, status, headers, body, http.StatusUnauthorized, "invalid_client",
		"Could not find auth receipt: unknown-mfa-receipt.")
	assert.Empty(t, headers.Get(mfaReceiptHeader))
	assert.Empty(t, headers.Get("X-Subject-Token"))
}
