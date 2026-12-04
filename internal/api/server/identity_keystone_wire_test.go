package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const keystoneTimestampPattern = `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.000000Z$`

func TestIdentityResponsesVaryOnAuthTokenAndCarryRequestIDs(t *testing.T) {
	instance := startServer(t, "")
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	token := headers.Get("X-Subject-Token")
	require.NotEmpty(t, token)
	auth := map[string]string{"X-Auth-Token": token}
	subject := map[string]string{"X-Auth-Token": token, "X-Subject-Token": token}
	badPassword := strings.Replace(scopedPasswordRequest, password, "wrong-password", 1)

	responses := map[string]http.Header{"issue": headers}
	_, rejectedHeaders, rejected := request(t, instance, http.MethodPost, tokensPath, badPassword, nil)
	responses["rejected"] = rejectedHeaders
	_, responses["validate"], _ = request(t, instance, http.MethodHead, tokensPath, "", subject)
	_, responses["inspect"], _ = request(t, instance, http.MethodGet, tokensPath, "", subject)
	_, responses["catalog"], _ = request(t, instance, http.MethodGet, catalogPath, "", auth)
	_, responses["projects"], _ = request(t, instance, http.MethodGet, identityPath+"/auth/projects", "", auth)
	_, responses["anonymous"], _ = request(t, instance, http.MethodGet, catalogPath, "", nil)

	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",
		"message":"The request you have made requires authentication."}}`, string(rejected))
	seen := map[string]bool{}
	for name, response := range responses {
		assert.Equal(t, []string{"X-Auth-Token"}, response.Values("Vary"), name)
		requestIDs := response.Values("X-Openstack-Request-Id")
		require.Len(t, requestIDs, 1, name)
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, requestIDs[0], name)
		assert.False(t, seen[requestIDs[0]], name)
		seen[requestIDs[0]] = true
	}
}

func TestIdentityTokenTimestampsUseSecondPrecisionMicroseconds(t *testing.T) {
	instance := startServer(t, "")
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	token := headers.Get("X-Subject-Token")

	status, _, inspected := request(t, instance, http.MethodGet, tokensPath, "", map[string]string{
		"X-Auth-Token": token, "X-Subject-Token": token,
	})
	require.Equal(t, http.StatusOK, status, "%s", inspected)

	for name, payload := range map[string][]byte{"issued": body, "inspected": inspected} {
		var result struct {
			Token struct {
				IssuedAt  string `json:"issued_at"`
				ExpiresAt string `json:"expires_at"`
			} `json:"token"`
		}
		require.NoError(t, json.Unmarshal(payload, &result), name)
		assert.Regexp(t, keystoneTimestampPattern, result.Token.IssuedAt, name)
		assert.Regexp(t, keystoneTimestampPattern, result.Token.ExpiresAt, name)
	}
}

func TestIdentityTokenRolesIncludeImpliedReader(t *testing.T) {
	instance := startServer(t, "")
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	token := headers.Get("X-Subject-Token")
	var issued struct {
		Token struct {
			User  namedResource   `json:"user"`
			Roles []namedResource `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	auth := map[string]string{"X-Auth-Token": token}
	credentialsPath := identityPath + "/users/" + issued.Token.User.ID + "/application_credentials"

	status, _, readerBody := request(t, instance, http.MethodPost, credentialsPath,
		`{"application_credential":{"name":"reader-only","roles":[{"name":"reader"}]}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", readerBody)
	status, _, memberBody := request(t, instance, http.MethodPost, credentialsPath,
		`{"application_credential":{"name":"member","roles":[{"name":"member"}]}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", memberBody)
	var readerOnly, member struct {
		Credential struct {
			ID     string          `json:"id"`
			Secret string          `json:"secret"`
			Roles  []namedResource `json:"roles"`
		} `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(readerBody, &readerOnly))
	require.NoError(t, json.Unmarshal(memberBody, &member))
	status, _, delegatedBody := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["application_credential"],"application_credential":{"id":%q,"secret":%q}}}}`,
		readerOnly.Credential.ID, readerOnly.Credential.Secret,
	), nil)
	require.Equal(t, http.StatusCreated, status, "%s", delegatedBody)
	var delegated struct {
		Token struct {
			Roles []namedResource `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(delegatedBody, &delegated))

	assert.ElementsMatch(t, []string{"member", "reader"}, roleNames(issued.Token.Roles))
	assert.Equal(t, []string{"reader"}, roleNames(readerOnly.Credential.Roles))
	assert.ElementsMatch(t, []string{"member", "reader"}, roleNames(member.Credential.Roles))
	assert.Equal(t, []string{"reader"}, roleNames(delegated.Token.Roles))
}

func TestApplicationCredentialRefusalsNameKeystoneActions(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": primary.Token()}
	foreign := identityPath + "/users/" + tokenUserID(t, second) + "/application_credentials"
	own := identityPath + "/users/" + tokenUserID(t, primary) + "/application_credentials"
	status, _, body := request(t, instance, http.MethodPost, own,
		`{"application_credential":{"name":"restricted"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var restricted struct {
		Credential struct {
			ID     string `json:"id"`
			Secret string `json:"secret"`
		} `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(body, &restricted))
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["application_credential"],"application_credential":{"id":%q,"secret":%q}}}}`,
		restricted.Credential.ID, restricted.Credential.Secret,
	), nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	delegated := map[string]string{"X-Auth-Token": headers.Get("X-Subject-Token")}

	refusals := map[string]struct {
		method, path, body string
		headers            map[string]string
		message            string
	}{
		"list foreign": {
			http.MethodGet, foreign, "", auth,
			"You are not authorized to perform the requested action: identity:list_application_credentials.",
		},
		"create foreign": {
			http.MethodPost, foreign, `{"application_credential":{"name":"foreign"}}`, auth,
			"You are not authorized to perform the requested action: identity:create_application_credential.",
		},
		"create restricted": {
			http.MethodPost, own, `{"application_credential":{"name":"nested"}}`, delegated,
			"You are not authorized to perform the requested action: Using method 'application_credential' " +
				"is not allowed for managing additional application credentials..",
		},
	}
	for name, refusal := range refusals {
		status, _, body := request(t, instance, refusal.method, refusal.path, refusal.body, refusal.headers)

		assert.Equal(t, http.StatusForbidden, status, name)
		assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":403,"title":"Forbidden","message":%q}}`, refusal.message),
			string(body), name)
	}
}

func TestApplicationCredentialCreateErrorsUseKeystoneMessages(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	collection := identityPath + "/users/" + tokenUserID(t, provider) + "/application_credentials"
	status, _, body := request(t, instance, http.MethodPost, collection,
		`{"application_credential":{"name":"taken"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	failures := map[string]struct {
		body    string
		status  int
		message string
	}{
		"unknown role": {
			`{"application_credential":{"name":"x","roles":[{"name":"auditor"}]}}`,
			http.StatusNotFound, "Role auditor is not defined",
		},
		"unassigned role": {
			`{"application_credential":{"name":"x","roles":[{"id":"unassigned"}]}}`,
			http.StatusBadRequest,
			"Invalid application credential: Cannot create an application credential with unassigned role",
		},
		"duplicate name": {
			`{"application_credential":{"name":"taken"}}`,
			http.StatusConflict,
			"Conflict occurred attempting to store application_credential - Duplicate entry found with name taken.",
		},
		"past expiry": {
			`{"application_credential":{"name":"x","expires_at":"2001-01-01T00:00:00"}}`,
			http.StatusBadRequest,
			"The 'expires_at' must not be before now. The server could not comply with the request since it " +
				"is either malformed or otherwise incorrect. The client is assumed to be in error.",
		},
	}
	for name, failure := range failures {
		status, _, body := request(t, instance, http.MethodPost, collection, failure.body, auth)

		assert.Equal(t, failure.status, status, name)
		assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
			failure.status, http.StatusText(failure.status), failure.message), string(body), name)
	}
}
