package server_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tokenProofMetadata struct {
	AuditIDs  []string  `json:"audit_ids"`
	Methods   []string  `json:"methods"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func tokenProofDetails(t *testing.T, provider *gophercloud.ProviderClient) (tokens.CreateResult, tokenProofMetadata) {
	t.Helper()
	issued, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	var details tokenProofMetadata
	require.NoError(t, issued.ExtractInto(&details))
	return issued, details
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/plugins/token.py
func TestGophercloudAuthenticatesWithScopedKeystoneToken(t *testing.T) {
	instance := startServer(t, "")
	parent := authenticate(t, instance)
	observer := authenticate(t, instance)
	ctx := t.Context()
	projectID := tokenProjectID(t, parent)
	_, parentDetails := tokenProofDetails(t, parent)
	require.Len(t, parentDetails.AuditIDs, 1)

	child, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath,
		TokenID:          parent.Token(),
		Scope:            &gophercloud.AuthScope{ProjectID: projectID},
	})

	require.NoError(t, err)
	childResult, childDetails := tokenProofDetails(t, child)
	assert.NotEqual(t, parent.Token(), child.Token())
	assert.Equal(t, projectID, tokenProjectID(t, child))
	assert.Equal(t, tokenUserID(t, parent), tokenUserID(t, child))
	assert.ElementsMatch(t, []string{"password", "token"}, childDetails.Methods)
	assert.Equal(t, parentDetails.ExpiresAt, childDetails.ExpiresAt)
	assert.False(t, childDetails.IssuedAt.Before(parentDetails.IssuedAt))
	require.Len(t, childDetails.AuditIDs, 2)
	assert.NotEqual(t, parentDetails.AuditIDs[0], childDetails.AuditIDs[0])
	assert.Equal(t, parentDetails.AuditIDs[0], childDetails.AuditIDs[1])
	client := identityClient(t, observer, instance.URL)
	read := tokens.Get(ctx, client, child.Token())
	require.NoError(t, read.Err)
	assert.Equal(t, childResult.Body, read.Body)
	readToken, err := read.ExtractToken()
	require.NoError(t, err)
	assert.Equal(t, child.Token(), readToken.ID)

	grandchild, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath,
		TokenID:          child.Token(),
		Scope:            &gophercloud.AuthScope{ProjectName: projectName, DomainName: "Default"},
	})

	require.NoError(t, err)
	grandchildResult, grandchildDetails := tokenProofDetails(t, grandchild)
	assert.NotEqual(t, child.Token(), grandchild.Token())
	assert.ElementsMatch(t, []string{"password", "token"}, grandchildDetails.Methods)
	assert.Equal(t, parentDetails.ExpiresAt, grandchildDetails.ExpiresAt)
	assert.False(t, grandchildDetails.IssuedAt.Before(childDetails.IssuedAt))
	require.Len(t, grandchildDetails.AuditIDs, 2)
	assert.NotEqual(t, childDetails.AuditIDs[0], grandchildDetails.AuditIDs[0])
	assert.Equal(t, parentDetails.AuditIDs[0], grandchildDetails.AuditIDs[1])
	assert.NotEqual(t, childDetails.AuditIDs[0], grandchildDetails.AuditIDs[1])
	read = tokens.Get(ctx, client, grandchild.Token())
	require.NoError(t, read.Err)
	assert.Equal(t, grandchildResult.Body, read.Body)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L428
func TestKeystoneTokenProofRevocationLineage(t *testing.T) {
	for _, tc := range []struct {
		name        string
		revokeChild bool
		cascade     bool
		query       string
		rootValid   bool
		childValid  bool
		grandValid  bool
	}{
		{name: "root cascade", cascade: true},
		{name: "unrecognized cascade defaults true", cascade: true, query: "?cascade=unrecognized"},
		{name: "empty cascade defaults true", cascade: true, query: "?cascade="},
		{name: "root without cascade", query: "?cascade=false", childValid: true, grandValid: true},
		{name: "zero cascade", query: "?cascade=0", childValid: true, grandValid: true},
		{name: "f cascade", query: "?cascade=f", childValid: true, grandValid: true},
		{name: "off cascade", query: "?cascade=off", childValid: true, grandValid: true},
		{name: "n cascade", query: "?cascade=n", childValid: true, grandValid: true},
		{name: "no cascade", query: "?cascade=no", childValid: true, grandValid: true},
		{name: "intermediate cascade", revokeChild: true, cascade: true, rootValid: true, grandValid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			root := authenticate(t, instance)
			independent := authenticate(t, instance)
			otherUser := authenticateSecond(t, instance)
			ctx := t.Context()
			projectID := tokenProjectID(t, root)
			mint := func(parent string) *gophercloud.ProviderClient {
				t.Helper()
				child, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
					IdentityEndpoint: instance.URL + identityPath, TokenID: parent,
					Scope: &gophercloud.AuthScope{ProjectID: projectID},
				})
				require.NoError(t, err)
				return child
			}
			child := mint(root.Token())
			grandchild := mint(child.Token())
			client := identityClient(t, independent, instance.URL)
			subject := root.Token()
			if tc.revokeChild {
				subject = child.Token()
			}

			if tc.query == "" {
				require.NoError(t, tokens.Revoke(ctx, client, subject).Err)
			} else {
				status, _, body := request(t, instance, http.MethodDelete, tokensPath+tc.query, "",
					map[string]string{"X-Auth-Token": independent.Token(), "X-Subject-Token": subject})
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
			}

			for _, expected := range []struct {
				token string
				valid bool
			}{
				{root.Token(), tc.rootValid},
				{child.Token(), tc.childValid},
				{grandchild.Token(), tc.grandValid},
				{independent.Token(), true},
			} {
				valid, err := tokens.Validate(ctx, client, expected.token)
				require.NoError(t, err)
				assert.Equal(t, expected.valid, valid)
			}
			valid, err := tokens.Validate(ctx, identityClient(t, otherUser, instance.URL), otherUser.Token())
			require.NoError(t, err)
			assert.True(t, valid)
			if !tc.cascade {
				newDescendant := mint(child.Token())
				_, rootDetails := tokenProofDetails(t, root)
				_, descendantDetails := tokenProofDetails(t, newDescendant)
				require.Len(t, descendantDetails.AuditIDs, 2)
				assert.Equal(t, rootDetails.AuditIDs[0], descendantDetails.AuditIDs[1])
				valid, err := tokens.Validate(ctx, client, newDescendant.Token())
				require.NoError(t, err)
				assert.True(t, valid)
			}
		})
	}
}

func TestKeystoneScopedTokenProofErrors(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	parent := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	revoked := authenticate(t, instance)
	projectID := tokenProjectID(t, parent)
	foreignProjectID := tokenProjectID(t, second)
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/identity/invalidate-token", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken, "X-Subject-Token": revoked.Token()})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	bodyFor := func(tokenJSON, project string) string {
		return fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%s}},"scope":{"project":{"id":%q}}}}`,
			tokenJSON, project)
	}
	for _, tc := range []struct {
		name    string
		body    string
		status  int
		message string
	}{
		{
			name: "empty proof", body: bodyFor(`""`, projectID),
			status: http.StatusNotFound, message: "No token in the request",
		},
		{
			name: "unknown proof", body: bodyFor(`"unknown-proof"`, projectID),
			status: http.StatusNotFound, message: "Could not find token: unknown-proof.",
		},
		{
			name: "revoked proof", body: bodyFor(fmt.Sprintf("%q", revoked.Token()), projectID),
			status: http.StatusNotFound, message: "Could not find token: " + revoked.Token() + ".",
		},
		{
			name: "unknown project before unknown proof", body: bodyFor(`"unknown-proof"`, "unknown-project"),
			status: http.StatusUnauthorized, message: "The request you have made requires authentication.",
		},
		{
			name: "foreign project after valid proof", body: bodyFor(fmt.Sprintf("%q", parent.Token()), foreignProjectID),
			status: http.StatusUnauthorized, message: "The request you have made requires authentication.",
		},
		{
			name: "unknown proof before foreign project authorization", body: bodyFor(`"unknown-proof"`, foreignProjectID),
			status: http.StatusNotFound, message: "Could not find token: unknown-proof.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tokensPath, tc.body, nil)

			requireJSON(t, headers)
			assert.Equal(t, tc.status, status, "%s", body)
			assertWireError(t, body, tc.status)
			assert.Empty(t, headers.Get("X-Subject-Token"))
			if tc.message != "" {
				assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
					tc.status, http.StatusText(tc.status), tc.message), string(body))
			}
		})
	}
	for _, invalid := range []struct{ name, body string }{
		{"missing scope", fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}}}}`, parent.Token())},
		{"missing token", fmt.Sprintf(`{"auth":{"identity":{"methods":["token"]},"scope":{"project":{"id":%q}}}}`, projectID)},
		{"missing proof ID", fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{}},"scope":{"project":{"id":%q}}}}`, projectID)},
		{"null proof", bodyFor(`null`, projectID)},
		{"number proof", bodyFor(`42`, projectID)},
		{"mixed methods", fmt.Sprintf(`{"auth":{"identity":{"methods":["token","password"],"token":{"id":%q}},"scope":{"project":{"id":%q}}}}`, parent.Token(), projectID)},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tokensPath, invalid.body, nil)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assertWireError(t, body, http.StatusBadRequest)
			assert.JSONEq(t, `{"error":{"code":400,"title":"Bad Request",`+
				`"message":"Expected a project-scoped password, token, or application credential authentication request."}}`, string(body))
			assert.Empty(t, headers.Get("X-Subject-Token"))
			assert.NotContains(t, string(body), parent.Token())
		})
	}
	client := identityClient(t, parent, instance.URL)
	for _, unrestricted := range []bool{false, true} {
		t.Run(fmt.Sprintf("delegated unrestricted %t", unrestricted), func(t *testing.T) {
			credential, err := applicationcredentials.Create(t.Context(), client, tokenUserID(t, parent),
				applicationcredentials.CreateOpts{Name: fmt.Sprintf("proof-%t", unrestricted), Unrestricted: unrestricted}).Extract()
			require.NoError(t, err)
			delegated, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
				IdentityEndpoint:            instance.URL + identityPath,
				ApplicationCredentialID:     credential.ID,
				ApplicationCredentialSecret: credential.Secret,
			})
			require.NoError(t, err)
			payload := bodyFor(fmt.Sprintf("%q", delegated.Token()), projectID)

			status, headers, body := request(t, instance, http.MethodPost, tokensPath, payload, nil)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden",`+
				`"message":"Using a delegated token to create another token is not allowed."}}`, string(body))
			assert.Empty(t, headers.Get("X-Subject-Token"))
			valid, err := tokens.Validate(t.Context(), client, delegated.Token())
			require.NoError(t, err)
			assert.True(t, valid)
		})
	}
}
