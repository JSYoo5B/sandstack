package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createUserBody(t *testing.T, instance *httptest.Server, admin, body string) map[string]any {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/users", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		User map[string]any `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.User
}

func userPasswordToken(t *testing.T, instance *httptest.Server, userID, password string) string {
	t.Helper()
	token, _ := issueToken(t, instance, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}}}}`,
		userID, password))
	return token
}

func decodeUserList(t *testing.T, data []byte) (names []string, links map[string]any, raw map[string]any) {
	t.Helper()
	require.NoError(t, json.Unmarshal(data, &raw))
	for _, user := range raw["users"].([]any) {
		names = append(names, user.(map[string]any)["name"].(string))
	}
	return names, raw["links"].(map[string]any), raw
}

func TestKeystoneUserListFiltersAndLinks(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createUserBody(t, instance, admin, `{"user":{"name":"wire-alpha","team":"blue"}}`)
	createUserBody(t, instance, admin, `{"user":{"name":"wire-beta","enabled":false}}`)

	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/users?name__startswith=wire-&enabled=0", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	names, links, raw := decodeUserList(t, data)
	assert.Equal(t, []string{"wire-beta"}, names)
	assert.Equal(t, instance.URL+identityPath+"/users?name__startswith=wire-&enabled=0", links["self"])
	assert.Nil(t, links["next"])
	assert.Nil(t, links["previous"])
	assert.NotContains(t, raw, "truncated")

	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/users?name=wire-alpha", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var listed struct {
		Users []map[string]any `json:"users"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	require.Len(t, listed.Users, 1)
	user := listed.Users[0]
	assert.Equal(t, "blue", user["team"])
	assert.Equal(t, "default", user["domain_id"])
	assert.Equal(t, map[string]any{}, user["options"])
	assert.Contains(t, user, "password_expires_at")
	assert.Nil(t, user["password_expires_at"])
	assert.Equal(t, map[string]any{"self": instance.URL + identityPath + "/users/" + user["id"].(string)}, user["links"])
}

func TestKeystoneUserListPagesByMarker(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, name := range []string{"page-a", "page-b", "page-c"} {
		createUserBody(t, instance, admin, fmt.Sprintf(`{"user":{"name":%q}}`, name))
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/users?limit=2", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	_, links, raw := decodeUserList(t, data)
	assert.Equal(t, true, raw["truncated"])
	users := raw["users"].([]any)
	require.Len(t, users, 2)
	last := users[1].(map[string]any)["id"].(string)
	assert.Equal(t, instance.URL+identityPath+"/users?limit=2&marker="+last, links["next"])

	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/users?marker=missing", "")
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Marker missing could not be found."}}`,
		string(data))
}

func TestKeystoneUserListRejectsInvalidQueries(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for name, test := range map[string]struct {
		query, message string
	}{
		"enabled value": {
			query: "enabled=maybe",
			message: "Invalid input for field/attribute enabled. Value: maybe. 'maybe' is not one of [True, 'True', " +
				"'TRUE', 'true', False, 'False', 'FALSE', 'false', '', '1', '0', 'y', 'Y', 'n', 'N', 'on', 'ON', " +
				"'off', 'OFF', 'yes', 'no']",
		},
		"empty name": {
			query:   "name=",
			message: "Invalid input for field/attribute name. Value: . '' should be non-empty",
		},
		"password expiry operator": {
			query: "password_expires_at=xx:2026-12-05T10:00:00Z",
			message: "The given operator xx is not valid. It must be one of the following: " +
				"'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'.",
		},
		"password expiry timestamp": {
			query:   "password_expires_at=lt:soon",
			message: "Timestamp not in expected format." + keystoneClientErrorSuffix,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/users?"+test.query, "")

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, badRequestBody(test.message), string(data))
		})
	}
}

func TestKeystoneUserListPolicy(t *testing.T) {
	instance := startServer(t, "")
	member, _ := issueToken(t, instance, scopedPasswordRequest)

	status, data := keystoneRequest(t, instance, member, http.MethodGet, "/users", "")
	anonymous, _, anonymousData := request(t, instance, http.MethodGet, identityPath+"/users?enabled=maybe", "", nil)

	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, forbiddenBody("identity:list_users"), string(data))
	assert.Equal(t, http.StatusBadRequest, anonymous, "%s", anonymousData)
}

func TestKeystoneUserUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	user := createUserBody(t, instance, admin, `{"user":{"name":"patch-me","password":"pw","description":"d"}}`)
	userID := user["id"].(string)
	token := userPasswordToken(t, instance, userID, "pw")

	status, data := keystoneRequest(t, instance, admin, http.MethodPatch, "/users/"+userID,
		`{"user":{"enabled":false,"team":"red","options":{"lock_password":true}}}`)

	require.Equal(t, http.StatusOK, status, "%s", data)
	var updated struct {
		User map[string]any `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &updated))
	assert.Equal(t, false, updated.User["enabled"])
	assert.Equal(t, "red", updated.User["team"])
	assert.Equal(t, map[string]any{"description": "d", "team": "red"}, updated.User["extra"])
	assert.Equal(t, map[string]any{"lock_password": true}, updated.User["options"])
	validate, _, _ := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": admin, "X-Subject-Token": token})
	assert.Equal(t, http.StatusNotFound, validate)

	for name, test := range map[string]struct{ body, message string }{
		"empty user":     {body: `{"user":{}}`, message: "Invalid input for field/attribute user. Value: {}. {} should be non-empty"},
		"other id":       {body: `{"user":{"id":"other"}}`, message: "Cannot change ID"},
		"other domain":   {body: `{"user":{"domain_id":"other"}}`, message: "Cannot change Domain ID"},
		"mfa duplicates": {body: `{"user":{"options":{"multi_factor_auth_rules":[["password","password"]]}}}`, message: "Invalid input for field/attribute 0. Value: ['password', 'password']. ['password', 'password'] has non-unique elements"},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodPatch, "/users/"+userID, test.body)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, badRequestBody(test.message), string(data))
		})
	}
}

func TestKeystoneUserPasswordStateErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	locked := createUserBody(t, instance, admin,
		`{"user":{"name":"locked","password":"pw","options":{"lock_password":true}}}`)["id"].(string)
	disabled := createUserBody(t, instance, admin,
		`{"user":{"name":"disabled","password":"pw","enabled":false}}`)["id"].(string)
	change := `{"user":{"original_password":"pw","password":"next"}}`

	lockedStatus, _, lockedData := request(t, instance, http.MethodPost,
		identityPath+"/users/"+locked+"/password", change, nil)
	disabledStatus, _, disabledData := request(t, instance, http.MethodPost,
		identityPath+"/users/"+disabled+"/password", change, nil)

	assert.Equal(t, http.StatusBadRequest, lockedStatus)
	assert.JSONEq(t, badRequestBody("You cannot change your password at this time due to password policy "+
		"disallowing password changes. Please contact your administrator to reset your password."), string(lockedData))
	assert.Equal(t, http.StatusUnauthorized, disabledStatus)
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized","message":"The account is disabled for user: `+
		disabled+`."}}`, string(disabledData))
}

func TestKeystoneRevokeUserTokens(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	userID := createUserBody(t, instance, admin, `{"user":{"name":"revoked","password":"pw"}}`)["id"].(string)
	token := userPasswordToken(t, instance, userID, "pw")
	member, _ := issueToken(t, instance, scopedPasswordRequest)

	forbidden, forbiddenData := keystoneRequest(t, instance, member, http.MethodDelete, "/users/"+userID+"/tokens", "")
	missing, missingData := keystoneRequest(t, instance, admin, http.MethodDelete, "/users/missing/tokens", "")
	own, ownData := keystoneRequest(t, instance, token, http.MethodDelete, "/users/"+userID+"/tokens", "")
	after, _ := keystoneRequest(t, instance, token, http.MethodGet, "/users/"+userID, "")

	assert.Equal(t, http.StatusForbidden, forbidden)
	assert.JSONEq(t, forbiddenBody("identity:revoke_tokens_for_user"), string(forbiddenData))
	assert.Equal(t, http.StatusNotFound, missing)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find user: missing."}}`,
		string(missingData))
	assert.Equal(t, http.StatusNoContent, own, "%s", ownData)
	assert.Empty(t, ownData)
	assert.Equal(t, http.StatusUnauthorized, after)
}

func TestGophercloudManagesUsers(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, TokenID: admin,
	})
	require.NoError(t, err)
	client := identityClient(t, provider, instance.URL)
	enabled := true

	created, err := users.Create(t.Context(), client, users.CreateOpts{
		Name: "sdk-user", DomainID: "default", Enabled: &enabled, Password: "first",
		Extra: map[string]any{"email": "sdk@example.test"},
	}).Extract()
	require.NoError(t, err)
	description := "managed"
	disabled := false
	updated, err := users.Update(t.Context(), client, created.ID, users.UpdateOpts{
		Description: &description, Enabled: &disabled, Password: "second",
		Options: map[users.Option]any{users.IgnorePasswordExpiry: true},
	}).Extract()
	require.NoError(t, err)
	pages, err := users.List(client, users.ListOpts{DomainID: "default", Enabled: &disabled}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := users.ExtractUsers(pages)
	require.NoError(t, err)

	assert.Equal(t, "sdk@example.test", created.Extra["email"])
	assert.False(t, updated.Enabled)
	assert.Equal(t, "managed", updated.Description)
	assert.Equal(t, map[string]any{"ignore_password_expiry": true}, updated.Options)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	require.NoError(t, users.Delete(t.Context(), client, created.ID).ExtractErr())
	_, err = users.Get(t.Context(), client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}
