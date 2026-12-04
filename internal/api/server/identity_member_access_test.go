package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	unauthorizedBody = `{"error":{"code":401,"title":"Unauthorized",` +
		`"message":"The request you have made requires authentication."}}`
	malformedScopeMessage = "Expecting to find system, project, domain, OS-TRUST:trust or unscoped in scope. " +
		"The server could not comply with the request since it is either malformed or otherwise incorrect. " +
		"The client is assumed to be in error."
)

func issueToken(t *testing.T, instance *httptest.Server, body string) (string, []byte) {
	t.Helper()
	status, headers, response := request(t, instance, http.MethodPost, tokensPath, body, nil)
	require.Equal(t, http.StatusCreated, status, "%s", response)
	token := headers.Get("X-Subject-Token")
	require.NotEmpty(t, token)
	return token, response
}

func scopedRequest(scope string) string {
	return fmt.Sprintf(`{"auth":{
  "identity":{"methods":["password"],"password":{"user":{"name":%q,"domain":{"name":"Default"},"password":%q}}},
  "scope":%s
}}`, username, password, scope)
}

func forbiddenBody(action string) string {
	return fmt.Sprintf(`{"error":{"code":403,"title":"Forbidden",`+
		`"message":"You are not authorized to perform the requested action: %s."}}`, action)
}

// Keystone refuses a domain, system, or trust scope the user does not hold
// with 401, and validates the scope shape with 400 first.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/core.py
func TestIdentityTokenScopesFixtureUsersDoNotHold(t *testing.T) {
	instance := startServer(t, "")
	unscoped, _ := issueToken(t, instance, passwordRequestWithoutScope())

	for name, test := range map[string]struct {
		body   string
		status int
		wire   string
	}{
		"domain by id":   {scopedRequest(`{"domain":{"id":"default"}}`), http.StatusUnauthorized, unauthorizedBody},
		"domain by name": {scopedRequest(`{"domain":{"name":"Default"}}`), http.StatusUnauthorized, unauthorizedBody},
		"system":         {scopedRequest(`{"system":{"all":true}}`), http.StatusUnauthorized, unauthorizedBody},
		"trust":          {scopedRequest(`{"OS-TRUST:trust":{"id":"missing"}}`), http.StatusUnauthorized, unauthorizedBody},
		"token domain scope": {
			fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},"scope":{"domain":{"id":"default"}}}}`,
				unscoped),
			http.StatusUnauthorized, unauthorizedBody,
		},
		"empty scope": {scopedRequest(`{}`), http.StatusBadRequest,
			`{"error":{"code":400,"title":"Bad Request","message":"` + malformedScopeMessage + `"}}`},
		"two scopes": {scopedRequest(`{"domain":{"id":"default"},"system":{"all":true}}`), http.StatusBadRequest,
			`{"error":{"code":400,"title":"Bad Request","message":"` + malformedScopeMessage + `"}}`},
		"empty project": {scopedRequest(`{"project":{}}`), http.StatusBadRequest,
			`{"error":{"code":400,"title":"Bad Request",` +
				`"message":"Invalid input for field scope/project: id or name must be present."}}`},
		"empty domain": {scopedRequest(`{"domain":{}}`), http.StatusBadRequest,
			`{"error":{"code":400,"title":"Bad Request",` +
				`"message":"Invalid input for field scope/domain: id or name must be present."}}`},
		"trust without id": {scopedRequest(`{"OS-TRUST:trust":{}}`), http.StatusBadRequest,
			`{"error":{"code":400,"title":"Bad Request","message":"Expecting to find trust_id in trust. ` +
				`The server could not comply with the request since it is either malformed or otherwise incorrect. ` +
				`The client is assumed to be in error."}}`},
	} {
		t.Run(name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tokensPath, test.body, nil)

			assert.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, test.wire, string(body))
			assert.Empty(t, headers.Get("X-Subject-Token"))
		})
	}
}

// Fernet tokens list methods in reverse configuration order, so a rescoped
// password token reports token before password.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/core.py
func TestIdentityRescopedTokenListsTokenMethodFirst(t *testing.T) {
	instance := startServer(t, "")
	unscoped, _ := issueToken(t, instance, passwordRequestWithoutScope())

	rescoped, body := issueToken(t, instance, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},`+
			`"scope":{"project":{"name":%q,"domain":{"name":"Default"}}}}}`, unscoped, projectName))
	_, _, inspected := request(t, instance, http.MethodGet, tokensPath+"?nocatalog", "",
		map[string]string{"X-Auth-Token": rescoped, "X-Subject-Token": rescoped})

	for name, payload := range map[string][]byte{"issued": body, "inspected": inspected} {
		var result struct {
			Token struct {
				Methods []string `json:"methods"`
			} `json:"token"`
		}
		require.NoError(t, json.Unmarshal(payload, &result), name)
		assert.Equal(t, []string{"token", "password"}, result.Token.Methods, name)
	}
}

// Keystone's default policy reserves these reads for administrators and
// authenticates the caller first.
// https://github.com/openstack/keystone/tree/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies
func TestIdentityAdministrativeReadsRefuseMembers(t *testing.T) {
	instance := startServer(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	auth := map[string]string{"X-Auth-Token": token}
	var details struct {
		Token struct {
			Roles []namedResource `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &details))
	require.NotEmpty(t, details.Token.Roles)

	for _, test := range []struct{ method, path, action string }{
		{http.MethodGet, "/roles", "identity:list_roles"},
		{http.MethodGet, "/role_inferences", "identity:list_role_inference_rules"},
		{http.MethodGet, "/role_assignments?user.id=x", "identity:list_role_assignments"},
		{http.MethodGet, "/domains", "identity:list_domains"},
		{http.MethodGet, "/projects", "identity:list_projects"},
		{http.MethodPost, "/projects", "identity:create_project"},
		{http.MethodGet, "/users", "identity:list_users"},
		{http.MethodGet, "/groups", "identity:list_groups"},
		{http.MethodGet, "/groups/missing", "identity:get_group"},
		{http.MethodGet, "/services", "identity:list_services"},
		{http.MethodGet, "/services/missing", "identity:get_service"},
		{http.MethodGet, "/endpoints", "identity:list_endpoints"},
		{http.MethodGet, "/endpoints/missing", "identity:get_endpoint"},
		{http.MethodGet, "/policies", "identity:list_policies"},
		{http.MethodGet, "/roles/" + details.Token.Roles[0].ID, "identity:get_role"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, identityPath+test.path, `{}`, auth)
			anonymousStatus, _, anonymous := request(t, instance, test.method, identityPath+test.path, `{}`, nil)

			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, forbiddenBody(test.action), string(body))
			assert.Equal(t, http.StatusUnauthorized, anonymousStatus)
			assert.JSONEq(t, unauthorizedBody, string(anonymous))
		})
	}

	status, _, body := request(t, instance, http.MethodGet, identityPath+"/roles/missing", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find role: missing."}}`, string(body))
}

// Keystone bootstrap defines admin, manager, member, reader, and service, so
// a member naming a role it does not hold gets 400 rather than 404.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/cmd/bootstrap.py#L178-L207
func TestIdentityBootstrapRolesAreKnownButUnassigned(t *testing.T) {
	instance := startServer(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	var details struct {
		Token struct {
			User namedResource `json:"user"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &details))
	collection := identityPath + "/users/" + details.Token.User.ID + "/application_credentials"

	for _, role := range []string{"admin", "manager", "service"} {
		status, _, body := request(t, instance, http.MethodPost, collection, fmt.Sprintf(
			`{"application_credential":{"name":%q,"roles":[{"name":%q}]}}`, role, role),
			map[string]string{"X-Auth-Token": token})

		assert.Equal(t, http.StatusBadRequest, status, role)
		assert.JSONEq(t, `{"error":{"code":400,"title":"Bad Request","message":`+
			`"Invalid application credential: Cannot create an application credential with unassigned role"}}`,
			string(body), role)
	}
}

func TestIdentityMemberReadsRegionsSystemGroupsAndTags(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	auth := map[string]string{"X-Auth-Token": token}
	_, second := issueToken(t, instance, passwordRequest(secondUsername, secondPassword, secondProjectName))
	var primary, other struct {
		Token struct {
			User    namedResource `json:"user"`
			Project namedResource `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &primary))
	require.NoError(t, json.Unmarshal(second, &other))
	origin := instance.URL + identityPath

	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/regions", http.StatusOK, `{"regions":[{"id":"RegionOne","description":"","parent_region_id":null,` +
			`"links":{"self":"` + origin + `/regions/RegionOne"}}],` +
			`"links":{"self":"` + origin + `/regions","previous":null,"next":null}}`},
		{"/regions/RegionOne", http.StatusOK, `{"region":{"id":"RegionOne","description":"",` +
			`"parent_region_id":null,"links":{"self":"` + origin + `/regions/RegionOne"}}}`},
		{"/regions/elsewhere", http.StatusNotFound,
			`{"error":{"code":404,"title":"Not Found","message":"Could not find region: elsewhere."}}`},
		{"/auth/system", http.StatusOK, `{"system":[],"links":{"self":"` + origin + `/auth/system"}}`},
		{"/users/" + primary.Token.User.ID + "/groups", http.StatusOK, `{"groups":[],` +
			`"links":{"self":"` + origin + "/users/" + primary.Token.User.ID + `/groups","previous":null,"next":null}}`},
		{"/users/" + other.Token.User.ID + "/groups", http.StatusForbidden,
			forbiddenBody("identity:list_groups_for_user")},
		{"/projects/" + primary.Token.Project.ID + "/tags", http.StatusOK,
			`{"links":{"self":"` + origin + `"},"tags":[]}`},
		{"/projects/" + other.Token.Project.ID + "/tags", http.StatusForbidden,
			forbiddenBody("identity:list_project_tags")},
	} {
		t.Run(test.path, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, identityPath+test.path, "", auth)
			anonymousStatus, _, _ := request(t, instance, http.MethodGet, identityPath+test.path, "", nil)

			assert.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, test.body, string(body))
			assert.Equal(t, http.StatusUnauthorized, anonymousStatus)
		})
	}
}

// Keystone stores EC2 credentials as Identity credentials whose ID is the
// SHA-256 of the access key, and filters the list to the caller's own.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/credentials.py#L174-L216
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L488-L500
func TestIdentityCredentialsExposeEC2Credentials(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	auth := map[string]string{"X-Auth-Token": token}
	secondToken, _ := issueToken(t, instance, passwordRequest(secondUsername, secondPassword, secondProjectName))
	secondAuth := map[string]string{"X-Auth-Token": secondToken}
	var details struct {
		Token struct {
			User    namedResource `json:"user"`
			Project namedResource `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &details))
	userID, projectID := details.Token.User.ID, details.Token.Project.ID
	status, _, body := request(t, instance, http.MethodPost, identityPath+"/users/"+userID+"/credentials/OS-EC2",
		fmt.Sprintf(`{"tenant_id":%q}`, projectID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Credential struct {
			Access string `json:"access"`
			Secret string `json:"secret"`
		} `json:"credential"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	digest := sha256.Sum256([]byte(created.Credential.Access))
	credentialID := hex.EncodeToString(digest[:])
	origin := instance.URL + identityPath
	expected := fmt.Sprintf(`{"id":%q,"user_id":%q,"project_id":%q,"type":"ec2","blob":%q,"links":{"self":%q}}`,
		credentialID, userID, projectID,
		fmt.Sprintf(`{"access": %q, "secret": %q, "trust_id": null}`, created.Credential.Access, created.Credential.Secret),
		origin+"/credentials/"+credentialID)

	_, _, listed := request(t, instance, http.MethodGet, identityPath+"/credentials?type=ec2", "", auth)
	_, _, otherType := request(t, instance, http.MethodGet, identityPath+"/credentials?type=totp", "", auth)
	_, _, secondList := request(t, instance, http.MethodGet, identityPath+"/credentials", "", secondAuth)
	readStatus, _, read := request(t, instance, http.MethodGet, identityPath+"/credentials/"+credentialID, "", auth)
	foreignStatus, _, foreign := request(t, instance, http.MethodGet,
		identityPath+"/credentials/"+credentialID, "", secondAuth)
	missingStatus, _, _ := request(t, instance, http.MethodGet, identityPath+"/credentials/missing", "", auth)
	foreignDelete, _, _ := request(t, instance, http.MethodDelete,
		identityPath+"/credentials/"+credentialID, "", secondAuth)
	deleteStatus, _, _ := request(t, instance, http.MethodDelete, identityPath+"/credentials/"+credentialID, "", auth)
	ec2Status, _, _ := request(t, instance, http.MethodGet,
		identityPath+"/users/"+userID+"/credentials/OS-EC2/"+created.Credential.Access, "", auth)

	assert.JSONEq(t, `{"credentials":[`+expected+`],`+
		`"links":{"self":"`+origin+`/credentials?type=ec2","previous":null,"next":null}}`, string(listed))
	assert.JSONEq(t, `{"credentials":[],`+
		`"links":{"self":"`+origin+`/credentials?type=totp","previous":null,"next":null}}`, string(otherType))
	assert.JSONEq(t, `{"credentials":[],`+
		`"links":{"self":"`+origin+`/credentials","previous":null,"next":null}}`, string(secondList))
	assert.Equal(t, http.StatusOK, readStatus)
	assert.JSONEq(t, `{"credential":`+expected+`}`, string(read))
	assert.Equal(t, http.StatusForbidden, foreignStatus)
	assert.JSONEq(t, forbiddenBody("identity:get_credential"), string(foreign))
	assert.Equal(t, http.StatusForbidden, missingStatus)
	assert.Equal(t, http.StatusForbidden, foreignDelete)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusNotFound, ec2Status)
}

func passwordRequestWithoutScope() string {
	return fmt.Sprintf(`{"auth":{
  "identity":{"methods":["password"],"password":{"user":{"name":%q,"domain":{"name":"Default"},"password":%q}}}
}}`, username, password)
}
