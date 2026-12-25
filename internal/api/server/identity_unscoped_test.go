package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newUnscopedIdentityClient(t *testing.T, identityURL string) (*gophercloud.ProviderClient, *gophercloud.ServiceClient) {
	t.Helper()
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: identityURL, Username: username, Password: password, DomainName: "Default",
	})
	require.NoError(t, err)
	client, err := openstack.NewIdentityV3(provider, gophercloud.EndpointOpts{})
	require.NoError(t, err)
	return provider, client
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L20-L104
func TestGophercloudBootstrapsProjectScopeFromUnscopedToken(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider, identity := newUnscopedIdentityClient(t, instance.URL+identityPath)
	assert.Equal(t, instance.URL+identityPath+"/", identity.Endpoint)
	userID := tokenUserID(t, provider)
	user, err := users.Get(ctx, identity, userID).Extract()
	require.NoError(t, err)
	assert.Equal(t, username, user.Name)
	pages, err := projects.ListAvailable(identity).AllPages(ctx)
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	require.Len(t, available, 1)
	assert.Equal(t, projectName, available[0].Name)
	pages, err = users.ListProjects(identity, userID).AllPages(ctx)
	require.NoError(t, err)
	owned, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	assert.Equal(t, available, owned)
	domainPages, err := domains.ListAvailable(identity).AllPages(ctx)
	require.NoError(t, err)
	availableDomains, err := domains.ExtractDomains(domainPages)
	require.NoError(t, err)
	assert.Empty(t, availableDomains)
	read := tokens.Get(ctx, identity, provider.Token())
	require.NoError(t, read.Err)
	issued, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	assert.Equal(t, issued.Body, read.Body)
	valid, err := tokens.Validate(ctx, identity, provider.Token())
	require.NoError(t, err)
	assert.True(t, valid)

	scoped, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath,
		TokenID:          provider.Token(),
		Scope:            &gophercloud.AuthScope{ProjectID: available[0].ID},
	})

	require.NoError(t, err)
	assert.NotEqual(t, provider.Token(), scoped.Token())
	assert.Equal(t, available[0].ID, tokenProjectID(t, scoped))
	client, err := openstack.NewNetworkV2(scoped, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	networkPages, err := networks.List(client, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(networkPages)
	require.NoError(t, err)
	index := slices.IndexFunc(listed, func(network networks.Network) bool { return network.ID == fixtureNetworkID })
	require.GreaterOrEqual(t, index, 0)
	fixture := listed[index]
	assert.Equal(t, networks.Network{
		ID: fixtureNetworkID, Name: "fixture-network", AdminStateUp: true, Status: "ACTIVE",
		Subnets: []string{}, TenantID: available[0].ID, ProjectID: available[0].ID,
		AvailabilityZoneHints: []string{}, Tags: []string{},
		CreatedAt: fixture.CreatedAt, UpdatedAt: fixture.CreatedAt, RevisionNumber: 1,
	}, fixture)
	assert.False(t, fixture.CreatedAt.IsZero())
}

func TestKeystoneUnscopedTokenWireAndIdentityReads(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	scoped := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	userID := tokenUserID(t, scoped)
	bodyForScope := func(scope string) string {
		return fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":%q,"domain":{"name":"Default"},"password":%q}}}%s}}`,
			username, password, scope)
	}
	var unscopedToken string
	for _, tc := range []struct{ name, scope string }{
		{"absent scope", ""},
		{"explicit unscoped", `,"scope":"unscoped"`},
		{"legacy unscoped", `,"scope":{"unscoped":{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tokensPath, bodyForScope(tc.scope), nil)

			require.Equal(t, http.StatusCreated, status, "%s", body)
			requireJSON(t, headers)
			unscopedToken = headers.Get("X-Subject-Token")
			require.NotEmpty(t, unscopedToken)
			var response struct {
				Token map[string]json.RawMessage `json:"token"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			for _, required := range []string{"user", "audit_ids", "issued_at", "expires_at", "methods"} {
				assert.Contains(t, response.Token, required)
			}
			for _, absent := range []string{"project", "roles", "is_domain", "catalog"} {
				assert.NotContains(t, response.Token, absent)
			}
			assert.JSONEq(t, `["password"]`, string(response.Token["methods"]))
			auth := map[string]string{"X-Auth-Token": unscopedToken, "X-Subject-Token": unscopedToken}
			readStatus, _, readBody := request(t, instance, http.MethodGet, tokensPath, "", auth)
			headStatus, _, headBody := request(t, instance, http.MethodHead, tokensPath, "", auth)
			require.Equal(t, http.StatusOK, readStatus, "%s", readBody)
			assert.JSONEq(t, string(body), string(readBody))
			assert.Equal(t, http.StatusOK, headStatus)
			assert.Empty(t, headBody)
		})
	}
	for _, invalidScope := range []string{`,"scope":null`, `,"scope":{}`} {
		status, headers, body := request(t, instance, http.MethodPost, tokensPath, bodyForScope(invalidScope), nil)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assertWireError(t, body, http.StatusBadRequest)
		assert.Empty(t, headers.Get("X-Subject-Token"))
	}
	auth := map[string]string{"X-Auth-Token": unscopedToken}
	for _, path := range []string{identityPath + "/users/" + userID,
		identityPath + "/users/" + userID + "/projects", authProjectsPath, authDomainsPath} {
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		headStatus, _, headBody := request(t, instance, http.MethodHead, path, "", auth)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusOK, status, "%s", body)
		assert.Equal(t, http.StatusOK, headStatus)
		assert.Empty(t, headBody)
		if path == authDomainsPath {
			assert.JSONEq(t, fmt.Sprintf(`{"domains":[],"links":{"self":%q,"previous":null,"next":null}}`,
				instance.URL+authDomainsPath), string(body))
		}
	}
	status, headers, body := request(t, instance, http.MethodGet, catalogPath, "", auth)

	requireJSON(t, headers)
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden",`+
		`"message":"You are not authorized to perform the requested action."}}`, string(body))
	headStatus, _, headBody := request(t, instance, http.MethodHead, catalogPath, "", auth)
	assert.Equal(t, http.StatusForbidden, headStatus)
	assert.Empty(t, headBody)
	for _, path := range []string{identityPath + "/users/" + tokenUserID(t, second),
		identityPath + "/users/" + tokenUserID(t, second) + "/projects"} {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assertWireError(t, body, http.StatusForbidden)
	}
	status, _, ports := request(t, instance, http.MethodGet, portsPath, "", auth)
	assert.Equal(t, http.StatusOK, status, "%s", ports)
	assert.JSONEq(t, `{"ports":[]}`, string(ports))
	for _, service := range []struct{ name, path string }{
		{"compute", computePath + "/servers/detail"},
		{"volume", volumePath + "/volumes/detail"},
		{"image", imagesPath},
	} {
		t.Run(service.name+" requires project scope", func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, service.path, "", auth)

			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.Empty(t, headers.Get("WWW-Authenticate"))
			switch service.name {
			case "image":
				assert.Contains(t, string(body), "You are not authorized to complete get_images action.")
			case "compute":
				requireJSON(t, headers)
				assert.JSONEq(t, `{"forbidden":{"code":403,"message":`+
					`"Policy doesn't allow os_compute_api:servers:detail to be performed."}}`, string(body))
			default:
				requireJSON(t, headers)
				assert.JSONEq(t, `{"forbidden":{"code":403,"message":"A project-scoped token is required."}}`, string(body))
			}
		})
	}
}

func TestGophercloudManagesUnscopedApplicationCredential(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, identity := newUnscopedIdentityClient(t, instance.URL+identityPath)
	ctx := t.Context()
	userID := tokenUserID(t, provider)
	result := applicationcredentials.Create(ctx, identity, userID,
		applicationcredentials.CreateOpts{Name: "unscoped-credential"})
	created, err := result.Extract()
	require.NoError(t, err)
	assert.Empty(t, created.ProjectID)
	assert.Equal(t, []applicationcredentials.Role{}, created.Roles)
	var response struct {
		Credential map[string]json.RawMessage `json:"application_credential"`
	}
	require.NoError(t, result.ExtractInto(&response))
	assert.JSONEq(t, `null`, string(response.Credential["project_id"]))
	assert.JSONEq(t, `[]`, string(response.Credential["roles"]))
	read, err := applicationcredentials.Get(ctx, identity, userID, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, read.ID)
	assert.Empty(t, read.Secret)
	pages, err := applicationcredentials.List(identity, userID, nil).AllPages(ctx)
	require.NoError(t, err)
	listed, err := applicationcredentials.ExtractApplicationCredentials(pages)
	require.NoError(t, err)
	assert.Equal(t, []applicationcredentials.ApplicationCredential{*read}, listed)
	scoped := authenticate(t, instance)
	scopedResult, ok := scoped.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	memberRoles, err := scopedResult.ExtractRoles()
	require.NoError(t, err)
	require.NotEmpty(t, memberRoles)
	for _, role := range []applicationcredentials.Role{{ID: memberRoles[0].ID}, {Name: "member"}} {
		_, err := applicationcredentials.Create(ctx, identity, userID, applicationcredentials.CreateOpts{
			Name: "escalated", Roles: []applicationcredentials.Role{role},
		}).Extract()

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	}
	second := authenticateSecond(t, instance)
	_, err = applicationcredentials.Get(ctx, identityClient(t, second, instance.URL), userID, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	delegated, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint:        instance.URL + identityPath,
		ApplicationCredentialID: created.ID, ApplicationCredentialSecret: created.Secret,
	})

	require.NoError(t, err)
	assert.Equal(t, userID, tokenUserID(t, delegated))
	delegatedResult, ok := delegated.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	var delegatedBody struct {
		Token map[string]json.RawMessage `json:"token"`
	}
	require.NoError(t, delegatedResult.Result.ExtractInto(&delegatedBody))
	assert.JSONEq(t, `["application_credential"]`, string(delegatedBody.Token["methods"]))
	for _, absent := range []string{"project", "roles", "is_domain", "catalog"} {
		assert.NotContains(t, delegatedBody.Token, absent)
	}
	_, err = openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, TokenID: delegated.Token(),
		Scope: &gophercloud.AuthScope{ProjectID: tokenProjectID(t, scoped)},
	})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	var denied gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &denied)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden",`+
		`"message":"You are not authorized to perform the requested action: Using a delegated token to create another token is not allowed.."}}`, string(denied.Body))
	require.NoError(t, applicationcredentials.Delete(ctx, identity, userID, created.ID).ExtractErr())
	valid, err := tokens.Validate(ctx, identity, delegated.Token())
	require.NoError(t, err)
	assert.False(t, valid)
	pages, err = applicationcredentials.List(identity, userID, nil).AllPages(ctx)
	require.NoError(t, err)
	remaining, err := applicationcredentials.ExtractApplicationCredentials(pages)
	require.NoError(t, err)
	assert.Empty(t, remaining)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/core.py#L288-L314
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/plugins/token.py#L114-L136
func TestGophercloudExchangesScopedProofForUnscopedTokenAndBack(t *testing.T) {
	instance := startServer(t, "")
	parent := authenticate(t, instance)
	identity := identityClient(t, parent, instance.URL)
	ctx := t.Context()
	_, parentDetails := tokenProofDetails(t, parent)
	require.Len(t, parentDetails.AuditIDs, 1)

	unscoped := tokens.Create(ctx, identity, &gophercloud.AuthOptions{TokenID: parent.Token()})

	require.NoError(t, unscoped.Err)
	unscopedID, err := unscoped.ExtractTokenID()
	require.NoError(t, err)
	require.NotEmpty(t, unscopedID)
	assert.NotEqual(t, parent.Token(), unscopedID)
	var unscopedDetails tokenProofMetadata
	require.NoError(t, unscoped.ExtractInto(&unscopedDetails))
	assert.ElementsMatch(t, []string{"password", "token"}, unscopedDetails.Methods)
	assert.Equal(t, parentDetails.ExpiresAt, unscopedDetails.ExpiresAt)
	assert.False(t, unscopedDetails.IssuedAt.Before(parentDetails.IssuedAt))
	require.Len(t, unscopedDetails.AuditIDs, 2)
	assert.NotEqual(t, parentDetails.AuditIDs[0], unscopedDetails.AuditIDs[0])
	assert.Equal(t, parentDetails.AuditIDs[0], unscopedDetails.AuditIDs[1])
	var response struct {
		Token map[string]json.RawMessage `json:"token"`
	}
	require.NoError(t, unscoped.Result.ExtractInto(&response))
	for _, absent := range []string{"project", "roles", "is_domain", "catalog"} {
		assert.NotContains(t, response.Token, absent)
	}
	read := tokens.Get(ctx, identity, unscopedID)
	require.NoError(t, read.Err)
	assert.Equal(t, unscoped.Body, read.Body)

	rescoped, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath,
		TokenID:          unscopedID,
		Scope:            &gophercloud.AuthScope{ProjectID: tokenProjectID(t, parent)},
	})

	require.NoError(t, err)
	assert.NotEqual(t, unscopedID, rescoped.Token())
	assert.Equal(t, tokenProjectID(t, parent), tokenProjectID(t, rescoped))
	assert.Equal(t, tokenUserID(t, parent), tokenUserID(t, rescoped))
	rescopedResult, rescopedDetails := tokenProofDetails(t, rescoped)
	assert.ElementsMatch(t, []string{"password", "token"}, rescopedDetails.Methods)
	assert.Equal(t, parentDetails.ExpiresAt, rescopedDetails.ExpiresAt)
	assert.False(t, rescopedDetails.IssuedAt.Before(unscopedDetails.IssuedAt))
	require.Len(t, rescopedDetails.AuditIDs, 2)
	assert.NotEqual(t, unscopedDetails.AuditIDs[0], rescopedDetails.AuditIDs[0])
	assert.Equal(t, parentDetails.AuditIDs[0], rescopedDetails.AuditIDs[1])
	roles, err := rescopedResult.ExtractRoles()
	require.NoError(t, err)
	require.Len(t, roles, 2)
	assert.ElementsMatch(t, []string{"member", "reader"}, []string{roles[0].Name, roles[1].Name})
	catalog, err := rescopedResult.ExtractServiceCatalog()
	require.NoError(t, err)
	assert.NotEmpty(t, catalog.Entries)
	read = tokens.Get(ctx, identity, unscopedID)
	require.NoError(t, read.Err)
	assert.Equal(t, unscoped.Body, read.Body)
}
