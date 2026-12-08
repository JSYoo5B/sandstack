package server_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const s3TokenExchangePath = identityPath + "/s3tokens"

func s3LegacyOptions(credential *ec2credentials.Credential, signed string) *ec2tokens.AuthOptions {
	mac := hmac.New(sha1.New, []byte(credential.Secret))
	_, _ = mac.Write([]byte(signed))
	return &ec2tokens.AuthOptions{
		Access: credential.Access, Token: []byte(signed), Signature: mac.Sum(nil),
	}
}

func s3SignedCredentials(t *testing.T, opts *ec2tokens.AuthOptions) map[string]any {
	t.Helper()
	body, err := opts.ToTokenV3CreateMap(nil)
	require.NoError(t, err)
	credentials := body["credentials"].(map[string]any)
	// Match ValidateS3Token's removal of EC2-only fields before sending JSON.
	for _, key := range []string{"body_hash", "headers", "host", "params", "path", "verb"} {
		delete(credentials, key)
	}
	return credentials
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 api/s3tokens.py
// renders the normal token representation without exposing a subject token ID.
func TestGophercloudValidatesS3SignaturesWithoutExposingTokenID(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	original, ok := f.owner.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	expectedRoles, err := original.ExtractRoles()
	require.NoError(t, err)
	expectedCatalog, err := original.ExtractServiceCatalog()
	require.NoError(t, err)
	serviceUser, err := users.Create(t.Context(), f.admin, users.CreateOpts{
		Name: "s3-service-caller", DomainID: "default", Password: grantUserPassword,
	}).Extract()
	require.NoError(t, err)
	pages, err := roles.List(f.admin, roles.ListOpts{Name: "service"}).AllPages(t.Context())
	require.NoError(t, err)
	serviceRoles, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	require.Len(t, serviceRoles, 1)
	require.NoError(t, roles.Assign(t.Context(), f.admin, serviceRoles[0].ID, roles.AssignOpts{
		UserID: serviceUser.ID, ProjectID: bootstrapProjectID,
	}).ExtractErr())
	serviceProvider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: f.instance.URL + identityPath,
		UserID:           serviceUser.ID, Password: grantUserPassword,
		Scope: &gophercloud.AuthScope{ProjectID: bootstrapProjectID},
	})
	require.NoError(t, err)
	now := time.Now().UTC()
	v4 := ec2ExchangeOptions(f.credential, "4", now)
	v4.Service = "s3"
	legacy := s3LegacyOptions(f.credential, "GET\n\n\n"+now.Format(http.TimeFormat)+"\n/bucket/key")
	for _, test := range []struct {
		name   string
		caller *gophercloud.ServiceClient
		opts   *ec2tokens.AuthOptions
	}{
		{"legacy admin", f.admin, legacy},
		{"V4 service", identityClient(t, serviceProvider, f.instance.URL), v4},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := ec2tokens.ValidateS3Token(t.Context(), test.caller, test.opts)
			require.NoError(t, result.Err)
			assert.Empty(t, result.Header.Values("X-Subject-Token"))
			id, err := result.ExtractTokenID()
			require.NoError(t, err)
			assert.Empty(t, id)
			user, err := result.ExtractUser()
			require.NoError(t, err)
			assert.Equal(t, f.credential.UserID, user.ID)
			project, err := result.ExtractProject()
			require.NoError(t, err)
			assert.Equal(t, f.credential.TenantID, project.ID)
			actualRoles, err := result.ExtractRoles()
			require.NoError(t, err)
			assert.ElementsMatch(t, expectedRoles, actualRoles)
			catalog, err := result.ExtractServiceCatalog()
			require.NoError(t, err)
			assert.Equal(t, expectedCatalog, catalog)
			var response struct {
				Token map[string]any `json:"token"`
			}
			require.NoError(t, result.Result.ExtractInto(&response))
			assert.Equal(t, []any{"ec2credential"}, response.Token["methods"])
		})
	}
	// Direct exchange remains independent of the owner's interactive MFA rule.
	_, err = users.Update(t.Context(), f.admin, f.credential.UserID, users.UpdateOpts{
		Options: map[users.Option]any{
			users.MultiFactorAuthEnabled: true,
			users.MultiFactorAuthRules:   [][]string{{"password", "token"}},
		},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, ec2tokens.ValidateS3Token(t.Context(), f.admin, legacy).Err)
	require.NoError(t, ec2credentials.Delete(
		t.Context(), f.admin, f.credential.UserID, f.credential.Access,
	).ExtractErr())
	result := ec2tokens.ValidateS3Token(t.Context(), f.admin, legacy)
	require.Error(t, result.Err)
	assert.True(t, gophercloud.ResponseCodeIs(result.Err, http.StatusNotFound))
}

func TestIdentityS3ExchangePolicyWrappersAndRouting(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	opts := s3LegacyOptions(f.credential, "GET\n\n\n"+time.Now().UTC().Format(http.TimeFormat)+"\n/bucket")
	proof := s3SignedCredentials(t, opts)
	signed := ec2JSON(t, map[string]any{"credentials": proof})
	for _, caller := range []struct {
		token  string
		status int
	}{
		{f.owner.Token(), http.StatusForbidden}, {"", http.StatusUnauthorized},
	} {
		status, body := keystoneRequest(t, f.instance, caller.token, http.MethodPost, "/s3tokens", signed)
		require.Equal(t, caller.status, status, "%s", body)
		if caller.status == http.StatusForbidden {
			assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:s3tokens_validate"), string(body))
		}
		status, _, body = request(t, f.instance, http.MethodPost, s3TokenExchangePath, "[",
			map[string]string{"X-Auth-Token": caller.token, "Content-Type": "application/json"})
		assertEC2ExchangeError(t, status, body, http.StatusBadRequest, identityInvalidJSONMessage)
	}
	for _, wrapper := range []string{"credentials", "credential", "ec2Credentials"} {
		payload := map[string]any{wrapper: proof}
		if wrapper != "credentials" {
			payload["credentials"] = map[string]any{}
		}
		status, headers, body := request(t, f.instance, http.MethodPost, s3TokenExchangePath,
			ec2JSON(t, payload), map[string]string{"X-Auth-Token": f.admin.TokenID})
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Empty(t, headers.Values("X-Subject-Token"))
	}
	for _, payload := range []string{"", "{}"} {
		status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/s3tokens", payload)
		assertEC2ExchangeError(t, status, body, http.StatusBadRequest, "request must include a request body")
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
		status, headers, body := request(t, f.instance, method, s3TokenExchangePath, "", nil)
		require.Equal(t, http.StatusMethodNotAllowed, status, "%s", body)
		assert.Contains(t, headers.Get("Allow"), "POST")
		if method == http.MethodHead {
			assert.Empty(t, body)
		}
	}
	status, headers, body := request(t, f.instance, http.MethodOptions, s3TokenExchangePath, "", nil)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, headers.Get("Allow"), "POST")
}

func TestIdentityS3ExchangeSignedTimestampAndFailureOrder(t *testing.T) {
	f := newEC2ExchangeFixture(t)
	now := time.Now().UTC()
	current := "GET\n\n\n" + now.Format(http.TimeFormat) + "\n/bucket"
	for _, test := range []struct {
		name, signed string
		status       int
		override     bool
	}{
		{"date", current, http.StatusOK, false},
		{"amz header", "GET\n\n\n\nx-amz-date:" + now.Format(time.RFC3339) + "\n/bucket", http.StatusOK, false},
		{"epoch", fmt.Sprintf("GET\n\n\n%d\n/bucket", now.Unix()), http.StatusOK, false},
		{"missing timestamp", "GET\n\n\n\n/bucket", http.StatusUnauthorized, false},
		{"stale", "GET\n\n\n" + now.Add(-time.Hour).Format(http.TimeFormat) + "\n/bucket", http.StatusUnauthorized, false},
		{"future", "GET\n\n\n" + now.Add(time.Hour).Format(http.TimeFormat) + "\n/bucket", http.StatusOK, false},
		{"unsigned timestamp override", "GET\n\n\n" + now.Add(-time.Hour).Format(http.TimeFormat) + "\n/bucket", http.StatusOK, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			proof := s3SignedCredentials(t, s3LegacyOptions(f.credential, test.signed))
			if test.override {
				proof["params"] = map[string]string{"Timestamp": now.Format(time.RFC3339)}
			}
			status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/s3tokens",
				ec2JSON(t, map[string]any{"credentials": proof}))
			require.Equal(t, test.status, status, "%s", body)
			if test.status == http.StatusUnauthorized {
				assertEC2ExchangeError(t, status, body, test.status, "The request you have made requires authentication.")
			}
		})
	}
	for _, test := range []struct {
		name   string
		mutate func(map[string]any)
		status int
	}{
		{"unknown access", func(p map[string]any) { p["access"] = "missing-access" }, http.StatusNotFound},
		{"bad signature", func(p map[string]any) { p["signature"] = "wrong" }, http.StatusUnauthorized},
		{"missing token", func(p map[string]any) { delete(p, "token") }, http.StatusInternalServerError},
		{"missing signature", func(p map[string]any) { delete(p, "signature") }, http.StatusInternalServerError},
		{"malformed base64", func(p map[string]any) { p["token"] = "a" }, http.StatusInternalServerError},
		{"nonASCII base64", func(p map[string]any) { p["token"] = "雪" }, http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			proof := s3SignedCredentials(t, s3LegacyOptions(f.credential, current))
			test.mutate(proof)
			status, body := keystoneRequest(t, f.instance, f.admin.TokenID, http.MethodPost, "/s3tokens",
				ec2JSON(t, map[string]any{"credentials": proof}))
			require.Equal(t, test.status, status, "%s", body)
			if test.status == http.StatusNotFound {
				assertEC2ExchangeError(t, status, body, test.status, "EC2 access key not found.")
			}
			if test.status == http.StatusUnauthorized {
				assertEC2ExchangeError(t, status, body, test.status,
					"The request you have made requires authentication.")
			}
		})
	}
}
