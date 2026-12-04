package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listEC2Credentials(
	t *testing.T, client *gophercloud.ServiceClient, userID string,
) []ec2credentials.Credential {
	t.Helper()
	pages, err := ec2credentials.List(client, userID).AllPages(t.Context())
	require.NoError(t, err)
	credentials, err := ec2credentials.ExtractCredentials(pages)
	require.NoError(t, err)
	return credentials
}

// Keystone EC2 credential management for the token's own user.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L435-L548
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/ec2_credential.py#L48-L102
func TestGophercloudManagesEC2Credentials(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ctx := t.Context()
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	userID := tokenUserID(t, provider)
	projectID := tokenProjectID(t, provider)
	secondProvider := authenticateSecond(t, instance)
	secondIdentity := identityClient(t, secondProvider, instance.URL)
	secondUserID := tokenUserID(t, secondProvider)
	secondProjectID := tokenProjectID(t, secondProvider)

	created, err := ec2credentials.Create(ctx, identity, userID,
		ec2credentials.CreateOpts{TenantID: projectID}).Extract()
	require.NoError(t, err)
	crossProject, err := ec2credentials.Create(ctx, identity, userID,
		ec2credentials.CreateOpts{TenantID: secondProjectID}).Extract()
	require.NoError(t, err)

	assert.Regexp(t, keystoneID, created.Access)
	assert.Regexp(t, keystoneID, created.Secret)
	assert.NotEqual(t, created.Access, created.Secret)
	assert.Equal(t, userID, created.UserID)
	assert.Equal(t, projectID, created.TenantID)
	assert.Empty(t, created.TrustID)
	assert.Equal(t, map[string]any{
		"self": instance.URL + identityPath + "/users/" + userID + "/credentials/OS-EC2/" + created.Access,
	}, created.Links)
	assert.Equal(t, secondProjectID, crossProject.TenantID)
	assert.NotEqual(t, created.Access, crossProject.Access)

	read, err := ec2credentials.Get(ctx, identity, userID, created.Access).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, read)
	assert.Equal(t, []ec2credentials.Credential{*created, *crossProject}, listEC2Credentials(t, identity, userID))
	assert.Empty(t, listEC2Credentials(t, secondIdentity, secondUserID))

	_, unknownProjectErr := ec2credentials.Create(ctx, identity, userID,
		ec2credentials.CreateOpts{TenantID: "unknown-project"}).Extract()
	_, otherUserCreateErr := ec2credentials.Create(ctx, identity, secondUserID,
		ec2credentials.CreateOpts{TenantID: projectID}).Extract()
	_, otherUserListErr := ec2credentials.List(identity, secondUserID).AllPages(ctx)
	_, otherOwnerGetErr := ec2credentials.Get(ctx, secondIdentity, secondUserID, created.Access).Extract()
	otherOwnerDeleteErr := ec2credentials.Delete(ctx, secondIdentity, secondUserID, created.Access).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(unknownProjectErr, http.StatusNotFound), "%v", unknownProjectErr)
	assert.True(t, gophercloud.ResponseCodeIs(otherUserCreateErr, http.StatusForbidden), "%v", otherUserCreateErr)
	assert.True(t, gophercloud.ResponseCodeIs(otherUserListErr, http.StatusForbidden), "%v", otherUserListErr)
	assert.True(t, gophercloud.ResponseCodeIs(otherOwnerGetErr, http.StatusForbidden), "%v", otherOwnerGetErr)
	assert.True(t, gophercloud.ResponseCodeIs(otherOwnerDeleteErr, http.StatusForbidden), "%v", otherOwnerDeleteErr)

	require.NoError(t, ec2credentials.Delete(ctx, identity, userID, created.Access).ExtractErr())

	_, err = ec2credentials.Get(ctx, identity, userID, created.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = ec2credentials.Delete(ctx, identity, userID, created.Access).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Equal(t, []ec2credentials.Credential{*crossProject}, listEC2Credentials(t, identity, userID))

	status, _, body := request(t, instance, http.MethodPost, resetControlPath, "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	identity = identityClient(t, authenticate(t, instance), instance.URL)

	assert.Empty(t, listEC2Credentials(t, identity, userID))
	_, err = ec2credentials.Get(ctx, identity, userID, crossProject.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// Keystone deletes a removed user's credentials and the credentials scoped to
// a removed project.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1407-L1424
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L524-L537
func TestFixtureRemovalRemovesEC2Credentials(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	userID := tokenUserID(t, provider)
	created := createControlFixture(t, instance, controlFixtureBody)
	controlProvider, err := openstack.AuthenticatedClient(ctx, controlAuthOptions(instance))
	require.NoError(t, err)
	controlIdentity := identityClient(t, controlProvider, instance.URL)
	controlCredential, err := ec2credentials.Create(ctx, controlIdentity, created.UserID,
		ec2credentials.CreateOpts{TenantID: created.ProjectID}).Extract()
	require.NoError(t, err)
	kept, err := ec2credentials.Create(ctx, identity, userID,
		ec2credentials.CreateOpts{TenantID: tokenProjectID(t, provider)}).Extract()
	require.NoError(t, err)
	_, err = ec2credentials.Create(ctx, identity, userID,
		ec2credentials.CreateOpts{TenantID: created.ProjectID}).Extract()
	require.NoError(t, err)
	require.Len(t, listEC2Credentials(t, identity, userID), 2)

	status, _, body := request(t, instance, http.MethodDelete, fixturesPath+"/"+created.UserID, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, []ec2credentials.Credential{*kept}, listEC2Credentials(t, identity, userID))
	_, err = ec2credentials.Get(ctx, identity, userID, controlCredential.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func TestEC2CredentialWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)
	projectID := tokenProjectID(t, provider)
	secondProvider := authenticateSecond(t, instance)
	secondUserID := tokenUserID(t, secondProvider)
	collection := identityPath + "/users/" + userID + "/credentials/OS-EC2"
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	secondAuth := map[string]string{"X-Auth-Token": secondProvider.Token()}
	decode := func(body []byte) map[string]json.RawMessage {
		t.Helper()
		var envelope map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &envelope))
		require.Equal(t, []string{"credential"}, slices.Collect(maps.Keys(envelope)))
		return envelope["credential"]
	}
	assertError := func(t *testing.T, body []byte, status int, message string) {
		t.Helper()
		assertWireError(t, body, status)
		var result struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, message, result.Error.Message)
	}

	// Create returns the converted credential with a self link keyed by the
	// access value.
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L52-L67
	status, headers, body := request(t, instance, http.MethodPost, collection,
		fmt.Sprintf(`{"tenant_id":%q}`, projectID), auth)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	created := decode(body)
	assert.ElementsMatch(t, []string{"user_id", "tenant_id", "access", "secret", "trust_id", "links"},
		slices.Collect(maps.Keys(created)))
	var access string
	require.NoError(t, json.Unmarshal(created["access"], &access))
	assert.Regexp(t, keystoneID, access)
	assert.JSONEq(t, fmt.Sprintf("%q", userID), string(created["user_id"]))
	assert.JSONEq(t, fmt.Sprintf("%q", projectID), string(created["tenant_id"]))
	assert.JSONEq(t, `null`, string(created["trust_id"]))
	assert.JSONEq(t, fmt.Sprintf(`{"self":%q}`, instance.URL+collection+"/"+access), string(created["links"]))

	status, _, body = request(t, instance, http.MethodGet, collection+"/"+access, "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, created, decode(body))

	status, _, body = request(t, instance, http.MethodHead, collection+"/"+access, "", auth)
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, body)

	// The collection wraps members with Keystone's collection links.
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L728-L735
	status, _, body = request(t, instance, http.MethodGet, collection+"?ignored=1", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Credentials []map[string]json.RawMessage `json:"credentials"`
		Links       map[string]json.RawMessage   `json:"links"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, []map[string]json.RawMessage{created}, listed.Credentials)
	assert.JSONEq(t, fmt.Sprintf(`{"self":%q,"previous":null,"next":null}`, instance.URL+collection+"?ignored=1"),
		string(mustJSON(t, listed.Links)))
	status, _, body = request(t, instance, http.MethodHead, collection, "", auth)
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, body)
	status, _, body = request(t, instance, http.MethodGet,
		identityPath+"/users/"+secondUserID+"/credentials/OS-EC2", "", secondAuth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, fmt.Sprintf(`{"credentials":[],"links":{"self":%q,"previous":null,"next":null}}`,
		instance.URL+identityPath+"/users/"+secondUserID+"/credentials/OS-EC2"), string(body))

	// Policy checks run before the project lookup, the project lookup runs
	// before the delegation check, and a non-object body fails JSON validation.
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L473-L503
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/json_body.py#L23-L82
	unscopedProvider, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	unscoped := unscopedProvider.Token()
	for name, test := range map[string]struct {
		path    string
		body    string
		headers map[string]string
		status  int
		message string
	}{
		"unknown project": {
			collection, `{"tenant_id":"unknown-project"}`, auth, http.StatusNotFound,
			"Could not find project: unknown-project.",
		},
		"missing project": {collection, `{}`, auth, http.StatusNotFound, "Could not find project: None."},
		"empty body":      {collection, ``, auth, http.StatusNotFound, "Could not find project: None."},
		"another user": {
			identityPath + "/users/" + secondUserID + "/credentials/OS-EC2",
			fmt.Sprintf(`{"tenant_id":%q}`, projectID), auth, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:ec2_create_credential.",
		},
		"unscoped token": {
			collection, fmt.Sprintf(`{"tenant_id":%q}`, projectID), map[string]string{"X-Auth-Token": unscoped},
			http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:ec2_create_credential.",
		},
		"array body": {collection, `[]`, auth, http.StatusBadRequest, malformedEC2JSON},
		"bad json":   {collection, `{"tenant_id":`, auth, http.StatusBadRequest, malformedEC2JSON},
		"no token": {
			collection, fmt.Sprintf(`{"tenant_id":%q}`, projectID), nil, http.StatusUnauthorized,
			"The request you have made requires authentication.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, test.path, test.body, test.headers)

			require.Equal(t, test.status, status, "%s", body)
			assertError(t, body, test.status, test.message)
		})
	}

	// Get and delete resolve the stored credential before the owner check.
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L170-L179
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/credential/backends/sql.py#L84-L88
	missingDigest := sha256.Sum256([]byte("missing"))
	for name, test := range map[string]struct {
		method  string
		path    string
		headers map[string]string
		status  int
		message string
	}{
		"unknown credential": {
			http.MethodGet, collection + "/missing", auth, http.StatusNotFound,
			"Could not find credential: " + hex.EncodeToString(missingDigest[:]) + ".",
		},
		"another owner get": {
			http.MethodGet, identityPath + "/users/" + secondUserID + "/credentials/OS-EC2/" + access, secondAuth,
			http.StatusForbidden, "You are not authorized to perform the requested action: identity:ec2_get_credential.",
		},
		"another owner delete": {
			http.MethodDelete, identityPath + "/users/" + secondUserID + "/credentials/OS-EC2/" + access, secondAuth,
			http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:ec2_delete_credential.",
		},
		"another owner list": {
			http.MethodGet, collection, secondAuth, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:ec2_list_credentials.",
		},
		"unknown path user": {
			http.MethodGet, identityPath + "/users/unknown-user/credentials/OS-EC2/" + access, auth,
			http.StatusNotFound, "Could not find user: unknown-user.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, "", test.headers)

			require.Equal(t, test.status, status, "%s", body)
			assertError(t, body, test.status, test.message)
		})
	}

	status, _, body = request(t, instance, http.MethodGet,
		identityPath+"/users/"+secondUserID+"/credentials/OS-EC2/"+access, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, created, decode(body))

	// Delegated tokens cannot use the OS-EC2 endpoints.
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L98-L108
	// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/delegation.py#L23-L83
	applicationCredential, err := applicationcredentials.Create(t.Context(),
		identityClient(t, provider, instance.URL), userID,
		applicationcredentials.CreateOpts{Name: "ec2", Unrestricted: true}).Extract()
	require.NoError(t, err)
	delegatedProvider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint:            instance.URL + identityPath,
		ApplicationCredentialID:     applicationCredential.ID,
		ApplicationCredentialSecret: applicationCredential.Secret,
	})
	require.NoError(t, err)
	delegated := map[string]string{"X-Auth-Token": delegatedProvider.Token()}
	for name, test := range map[string]struct {
		method string
		path   string
		body   string
	}{
		"create": {http.MethodPost, collection, fmt.Sprintf(`{"tenant_id":%q}`, projectID)},
		"list":   {http.MethodGet, collection, ""},
		"get":    {http.MethodGet, collection + "/" + access, ""},
		"delete": {http.MethodDelete, collection + "/" + access, ""},
	} {
		t.Run("delegated "+name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, test.body, delegated)

			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assertError(t, body, http.StatusForbidden,
				"You are not authorized to perform the requested action: "+
					"Delegated tokens cannot access credentials directly.")
		})
	}

	status, _, body = request(t, instance, http.MethodDelete, collection+"/"+access, "", auth)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = request(t, instance, http.MethodGet, collection, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, fmt.Sprintf(`{"credentials":[],"links":{"self":%q,"previous":null,"next":null}}`,
		instance.URL+collection), string(body))
}

const malformedEC2JSON = "Expecting to find valid JSON in request body. The server could not comply with " +
	"the request since it is either malformed or otherwise incorrect. The client is assumed to be in error."

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return data
}
