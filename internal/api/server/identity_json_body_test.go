package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const identityInvalidJSONMessage = "Expecting to find valid JSON in request body." + keystoneClientErrorSuffix
const identityWrongMIMEMessage = "Expecting to find application/json in Content-Type header." + keystoneClientErrorSuffix

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 server/flask/request_processing/json_body.py.
func TestIdentityJSONBodyPrecheckPrecedesAuthentication(t *testing.T) {
	instance := startServer(t, "")
	status, headers, body := request(t, instance, http.MethodPost, identityPath+"/users", "{",
		map[string]string{"X-Auth-Token": "invalid-token", "Content-Type": "application/json"})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": 400, "title": "Bad Request", "message": identityInvalidJSONMessage,
	}), string(body))
}

func TestIdentityJSONBodyPrecheckPrecedesPolicyLookupAndMethodDispatch(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	for _, route := range []struct{ name, method, path, caller string }{
		{"normal admin create", http.MethodPost, identityPath + "/projects", admin},
		{"password authentication", http.MethodPost, tokensPath, ""},
		{"legacy config", http.MethodPut, identityPath + "/domains/missing-domain/config", member},
		{"OAuth1 create", http.MethodPost, identityPath + "/OS-OAUTH1/consumers", "invalid-token"},
		{"GET", http.MethodGet, identityPath + "/users/missing-user", "invalid-token"},
		{"HEAD", http.MethodHead, identityPath + "/users/missing-user", ""},
		{"DELETE", http.MethodDelete, identityPath + "/OS-OAUTH1/consumers/missing-consumer", member},
		{"OPTIONS", http.MethodOptions, identityPath + "/OS-OAUTH1/consumers", ""},
		{"unknown route", http.MethodPatch, identityPath + "/not-implemented", ""},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, payload := range []struct{ name, body, contentType, message string }{
				{"malformed", "{", "application/json", identityInvalidJSONMessage},
				{"nonobject", "[]", "application/json", identityInvalidJSONMessage},
				{"wrong MIME", "{}", "text/plain", identityWrongMIMEMessage},
			} {
				t.Run(payload.name, func(t *testing.T) {
					status, headers, body := request(t, instance, route.method, route.path, payload.body,
						map[string]string{"X-Auth-Token": route.caller, "Content-Type": payload.contentType})
					if route.method == http.MethodOptions {
						assert.Equal(t, http.StatusOK, status)
						assert.Empty(t, body)
						return
					}
					require.Equal(t, http.StatusBadRequest, status, "%s", body)
					requireJSON(t, headers)
					if route.method == http.MethodHead {
						assert.Empty(t, body)
					} else {
						assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
							"code": 400, "title": "Bad Request", "message": payload.message,
						}), string(body))
					}
				})
			}
		})
	}
	// A valid object still reaches each route's established policy/lookup phase.
	for _, test := range []struct {
		method, path, caller, body string
		status                     int
	}{
		{http.MethodPost, identityPath + "/users", "invalid-token", "{}", http.StatusUnauthorized},
		{http.MethodPost, identityPath + "/OS-OAUTH1/consumers", member, `{"consumer":{}}`, http.StatusForbidden},
		{http.MethodPut, identityPath + "/domains/missing-domain/config", admin, `{"config":{}}`, http.StatusNotFound},
		{http.MethodGet, identityPath + "/not-implemented", "", "{}", http.StatusNotFound},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, map[string]string{"X-Auth-Token": test.caller})
		assert.Equal(t, test.status, status, "%s", body)
	}
}

func TestIdentityJSONBodyMIMEEmptyAndServiceIsolation(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, contentType := range []string{"application/vnd.sandstack+json", "Application/JSON; charset=utf-8", ""} {
		status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest,
			map[string]string{"Content-Type": contentType})
		require.Equal(t, http.StatusCreated, status, "%s", body)
		requireJSON(t, headers)
		require.NotEmpty(t, headers.Get("X-Subject-Token"))
	}
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest,
		map[string]string{"Content-Type": "text/vnd.sandstack+json"})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": 400, "title": "Bad Request", "message": identityWrongMIMEMessage,
	}), string(body))
	// Zero bytes skip MIME validation; whitespace is a nonempty invalid body.
	status, _, body = request(t, instance, http.MethodGet, identityPath+"/users", "",
		map[string]string{"X-Auth-Token": admin, "Content-Type": "text/plain"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, identityPath+"/users", "",
		map[string]string{"X-Auth-Token": "invalid-token", "Content-Type": "text/plain"})
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, identityPath+"/users", " ",
		map[string]string{"X-Auth-Token": admin, "Content-Type": "application/json"})
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	provider := authenticate(t, instance)
	identity := identityClient(t, provider, instance.URL)
	credential, err := applicationcredentials.Create(
		t.Context(), identity, tokenUserID(t, provider),
		applicationcredentials.CreateOpts{Name: "json-precheck-oauth2"},
	).Extract()
	require.NoError(t, err)
	status, headers, body = request(t, instance, http.MethodPost, oauth2TokenPath, oauth2Form(credential).Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	requireOAuth2Success(t, status, headers, body)
	baselineStatus, _, baseline := request(t, instance, http.MethodGet, networksPath, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, baselineStatus, "%s", baseline)
	status, _, body = request(t, instance, http.MethodGet, networksPath, "[",
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "text/plain"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(baseline), string(body))
	status, _, body = request(t, instance, http.MethodPost, "/identity-extra/v3/users", "{", nil)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func TestIdentityJSONBodyEarlyFailureJournalPrivacy(t *testing.T) {
	instance := startServer(t, "")
	type entry struct {
		Sequence uint64 `json:"sequence"`
		Method   string `json:"method"`
		Route    string `json:"route"`
		Status   int    `json:"status"`
	}
	journal := func() []entry {
		t.Helper()
		// Controls are outside Identity's precheck and journal recording.
		status, headers, body := request(t, instance, http.MethodGet, "/_sandstack/requests", "{",
			map[string]string{"X-SandStack-Admin-Token": adminToken, "Content-Type": "text/plain"})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var result struct {
			Requests []entry `json:"requests"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.NotContains(t, string(body), "private-path-sentinel")
		assert.NotContains(t, string(body), "private-query-sentinel")
		assert.NotContains(t, string(body), "private-body-sentinel")
		assert.NotContains(t, string(body), "private%2Fpath-sentinel")
		assert.NotContains(t, string(body), "private/path-sentinel")
		return result.Requests
	}
	require.Empty(t, journal())
	status, _, body := request(t, instance, http.MethodPost, identityPath+"/users", `{"private-body-sentinel":`,
		map[string]string{"X-Auth-Token": "invalid-token"})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	recorded := journal()
	require.Len(t, recorded, 1)
	assert.Equal(t, http.MethodPost, recorded[0].Method)
	assert.Equal(t, identityPath+"/users", recorded[0].Route)
	assert.Equal(t, http.StatusBadRequest, recorded[0].Status)
	assert.Positive(t, recorded[0].Sequence)
	status, _, body = request(t, instance, http.MethodPost,
		identityPath+"/users/private%2Fpath-sentinel/password", "{", nil)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	withEncodedID := journal()
	require.Len(t, withEncodedID, 2)
	assert.Equal(t, recorded[0], withEncodedID[0])
	assert.Equal(t, http.MethodPost, withEncodedID[1].Method)
	assert.Equal(t, identityPath+"/users/{userID}/password", withEncodedID[1].Route)
	assert.Equal(t, http.StatusBadRequest, withEncodedID[1].Status)
	assert.Greater(t, withEncodedID[1].Sequence, recorded[0].Sequence)
	recorded = withEncodedID
	status, _, body = request(t, instance, http.MethodPost,
		identityPath+"/private-path-sentinel?private-query-sentinel=yes", "{", nil)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Equal(t, recorded, journal())
}
