package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L360-L382
func TestGophercloudChangesOwnKeystonePassword(t *testing.T) {
	var elapsed atomic.Int64
	start := time.Now()
	instance := startServerWithClock(t, func() time.Time { return start.Add(time.Duration(elapsed.Load())) })
	createControlFixture(t, instance, secondFixtureBody)
	primary := authenticate(t, instance)
	otherSession := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	identity := identityClient(t, primary, instance.URL)
	ctx := t.Context()
	userID := tokenUserID(t, primary)
	credential, err := applicationcredentials.Create(ctx, identity, userID,
		applicationcredentials.CreateOpts{Name: "password-change-survivor"}).Extract()
	require.NoError(t, err)
	applicationSession := func() *gophercloud.ProviderClient {
		t.Helper()
		provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
			IdentityEndpoint:            instance.URL + identityPath,
			ApplicationCredentialID:     credential.ID,
			ApplicationCredentialSecret: credential.Secret,
		})
		require.NoError(t, err)
		return provider
	}
	delegated := applicationSession()
	newPassword := "rotated-fixture-password"

	err = users.ChangePassword(ctx, identity, userID, users.ChangePasswordOpts{
		OriginalPassword: password, Password: newPassword,
	}).ExtractErr()

	require.NoError(t, err)
	for _, invalidated := range []*gophercloud.ProviderClient{primary, otherSession, delegated} {
		_, err := users.Get(ctx, identityClient(t, invalidated, instance.URL), userID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	}
	_, err = users.Get(ctx, identityClient(t, second, instance.URL), tokenUserID(t, second)).Extract()
	require.NoError(t, err)
	authOptions := gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath,
		Username:         username, Password: password, DomainName: "Default", TenantName: projectName,
	}
	_, oldErr := openstack.AuthenticatedClient(ctx, authOptions)
	assert.True(t, gophercloud.ResponseCodeIs(oldErr, http.StatusUnauthorized), "%v", oldErr)
	authOptions.Password = newPassword
	elapsed.Add(int64(time.Second))
	rotated, err := openstack.AuthenticatedClient(ctx, authOptions)
	require.NoError(t, err)
	assert.Equal(t, userID, tokenUserID(t, rotated))
	assert.Equal(t, tokenProjectID(t, primary), tokenProjectID(t, rotated))
	newDelegated := applicationSession()
	assert.NotEqual(t, delegated.Token(), newDelegated.Token())
	credentialRead, err := applicationcredentials.Get(ctx, identityClient(t, rotated, instance.URL), userID, credential.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, credential.ID, credentialRead.ID)
	valid, err := tokens.Validate(ctx, identityClient(t, rotated, instance.URL), newDelegated.Token())
	require.NoError(t, err)
	assert.True(t, valid)

	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, changedErr := openstack.AuthenticatedClient(ctx, authOptions)
	assert.True(t, gophercloud.ResponseCodeIs(changedErr, http.StatusUnauthorized), "%v", changedErr)
	restored := authenticate(t, instance)
	assert.Equal(t, userID, tokenUserID(t, restored))
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/password_hashing.py#L83-L120
func TestKeystonePasswordChangeAllowsEmptyAndTruncatesUTF8Bytes(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)
	path := identityPath + "/users/" + userID + "/password"
	change := func(original, next string) {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"user": map[string]string{
			"original_password": original, "password": next,
		}})
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPost, path, string(payload), nil)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	issue := func(value string) (int, http.Header, []byte) {
		t.Helper()
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		payload := strings.Replace(scopedPasswordRequest, fmt.Sprintf("%q", password), string(encoded), 1)
		return request(t, instance, http.MethodPost, tokensPath, payload, nil)
	}

	change(password, "")
	status, headers, body := issue("")
	require.Equal(t, http.StatusCreated, status, "%s", body)
	emptyToken := headers.Get("X-Subject-Token")
	require.NotEmpty(t, emptyToken)
	// BCrypt's terminal-NUL key expansion makes these inputs equivalent.
	status, _, body = issue("\x00")
	require.Equal(t, http.StatusCreated, status, "%s", body)
	change("", "")
	status, _, body = request(t, instance, http.MethodGet, identityPath+"/users/"+userID, "",
		map[string]string{"X-Auth-Token": emptyToken})
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)

	// These passwords share their first 72 UTF-8 bytes, ending inside a rune.
	longPassword := strings.Repeat("a", 71) + "界-original"
	equivalent := strings.Repeat("a", 71) + "男-equivalent"
	change("", longPassword)
	status, _, body = issue(equivalent)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	status, _, body = issue("b" + longPassword[1:])
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	change(equivalent, "final-fixture-password")
	status, _, body = issue("final-fixture-password")
	assert.Equal(t, http.StatusCreated, status, "%s", body)
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/identity/schema.py#L395-L415
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/server/flask/common.py#L898-L900
func TestKeystonePasswordChangeWireValidationAndProof(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)
	path := identityPath + "/users/" + userID + "/password"
	const candidate = "sensitive-new-value"
	const schemaText = "{'type': 'object',\n" +
		"     'properties': {'original_password': {'type': 'string'},\n" +
		"                    'password': {'type': 'string'}},\n" +
		"     'required': ['original_password', 'password'],\n" +
		"     'additionalProperties': False}"
	failure := func(message, keyword, instance string) string {
		return message + "\n\nFailed validating '" + keyword + "' in schema:\n    " + schemaText +
			"\n\nOn instance:\n    " + instance
	}
	wrongType := func(field, value string) string {
		return "Invalid input for field '" + field + "': " + value + " is not of type 'string'\n\n" +
			"Failed validating 'type' in schema['properties']['" + field + "']:\n    {'type': 'string'}\n\n" +
			"On instance['" + field + "']:\n    " + value
	}
	missingOriginal := failure("'original_password' is a required property", "required", "{}")
	for _, tc := range []struct{ name, body, message string }{
		{"missing body", "", missingOriginal},
		{"missing user", `{}`, missingOriginal},
		{"empty user", `{"user":{}}`, missingOriginal},
		{"null user", `{"user":null}`, failure("None is not of type 'object'", "type", "None")},
		{"string user", `{"user":"x"}`, failure("'x' is not of type 'object'", "type", "'x'")},
		{"missing original", `{"user":{"password":"x"}}`,
			failure("'original_password' is a required property", "required", "{'password': 'x'}")},
		{"missing new", `{"user":{"original_password":"x"}}`,
			failure("'password' is a required property", "required", "{'original_password': 'x'}")},
		{"null original", `{"user":{"original_password":null,"password":"x"}}`, wrongType("original_password", "None")},
		{"number new", `{"user":{"password":42}}`, wrongType("password", "42")},
		{"extra inner field", `{"user":{"original_password":"x","password":"y","extra":true}}`, failure(
			"Additional properties are not allowed ('extra' was unexpected)", "additionalProperties",
			"{'original_password': 'x', 'password': 'y', 'extra': True}")},
		{"malformed JSON", `{"user":`, identityInvalidJSONMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, path, tc.body, nil)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
				"code": 400, "title": "Bad Request", "message": tc.message,
			}), string(body))
		})
	}
	for _, tc := range []struct {
		name     string
		userID   string
		original string
	}{
		{"wrong original", userID, "wrong-original-secret"},
		{"unknown user", "00000000000000000000000000000000", password},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"user":{"original_password":%q,"password":%q}}`, tc.original, candidate)
			status, headers, body := request(t, instance, http.MethodPost,
				identityPath+"/users/"+tc.userID+"/password", payload, nil)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
			assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",`+
				`"message":"The request you have made requires authentication."}}`, string(body))
			assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
			assert.NotContains(t, string(body), candidate)
			assert.NotContains(t, string(body), tc.original)
		})
	}
	_, err := users.Get(t.Context(), identityClient(t, provider, instance.URL), userID).Extract()
	require.NoError(t, err)
	_ = authenticate(t, instance)
	payload := fmt.Sprintf(`{"user":{"original_password":%q,"password":%q},"extra":true}`, password, password)

	status, headers, body := request(t, instance, http.MethodPost, path+"?ignored=true", payload,
		map[string]string{"Content-Type": "text/plain", "X-Auth-Token": "invalid-token"})

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": 400, "title": "Bad Request", "message": identityWrongMIMEMessage,
	}), string(body))
	_, err = users.Get(t.Context(), identityClient(t, provider, instance.URL), userID).Extract()
	require.NoError(t, err)
	status, headers, body = request(t, instance, http.MethodPost, path+"?ignored=true", payload,
		map[string]string{"Content-Type": "application/json", "X-Auth-Token": "invalid-token"})
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	assert.Empty(t, headers.Get("X-Subject-Token"))
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	_, err = users.Get(t.Context(), identityClient(t, provider, instance.URL), userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	_ = authenticate(t, instance)
}
