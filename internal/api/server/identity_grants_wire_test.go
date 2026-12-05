package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	managerRoleID      = "1c3f4d6e8a0b4c2d9e7f5a3b1c0d2e4f"
	grantUserPassword  = "grant-user-password"
	forbiddenGrantBody = `{"error":{"code":403,"title":"Forbidden",` +
		`"message":"You are not authorized to perform the requested action: %s."}}`
)

func createGrantResource(t *testing.T, instance *httptest.Server, admin, kind, body string) string {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/"+kind+"s", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created map[string]map[string]any
	require.NoError(t, json.Unmarshal(data, &created))
	id, ok := created[kind]["id"].(string)
	require.True(t, ok, "%s", data)
	return id
}

func createGrantDomain(t *testing.T, instance *httptest.Server, admin, name string) string {
	t.Helper()
	return createGrantResource(t, instance, admin, "project",
		fmt.Sprintf(`{"project":{"name":%q,"is_domain":true}}`, name))
}

func createGrantProject(t *testing.T, instance *httptest.Server, admin, name, domainID string) string {
	t.Helper()
	return createGrantResource(t, instance, admin, "project",
		fmt.Sprintf(`{"project":{"name":%q,"domain_id":%q}}`, name, domainID))
}

func createGrantUser(t *testing.T, instance *httptest.Server, admin, name, domainID string) string {
	t.Helper()
	return createGrantResource(t, instance, admin, "user",
		fmt.Sprintf(`{"user":{"name":%q,"domain_id":%q,"password":%q}}`, name, domainID, grantUserPassword))
}

func scopedUserToken(t *testing.T, instance *httptest.Server, userID, scope string) (int, string, []byte) {
	t.Helper()
	body := fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},`+
		`"scope":%s}}`, userID, grantUserPassword, scope)
	status, headers, data := request(t, instance, http.MethodPost, tokensPath, body, nil)
	return status, headers.Get("X-Subject-Token"), data
}

func TestProjectUserGrantsOverTheWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createGrantProject(t, instance, admin, "wire-grant-project", "default")
	user := createGrantUser(t, instance, admin, "wire-grant-user", "default")
	rolesPath := "/projects/" + project + "/users/" + user + "/roles"

	created, createBody := keystoneRequest(t, instance, admin, http.MethodPut, rolesPath+"/"+readerRoleID, "")
	repeated, _ := keystoneRequest(t, instance, admin, http.MethodPut, rolesPath+"/"+readerRoleID, "")
	checked, _ := keystoneRequest(t, instance, admin, http.MethodGet, rolesPath+"/"+readerRoleID, "")
	headed, headBody := keystoneRequest(t, instance, admin, http.MethodHead, rolesPath+"/"+readerRoleID, "")
	listed, listBody := keystoneRequest(t, instance, admin, http.MethodGet, rolesPath+"?limit=5", "")

	require.Equal(t, http.StatusNoContent, created, "%s", createBody)
	assert.Equal(t, http.StatusNoContent, repeated)
	assert.Equal(t, http.StatusNoContent, checked)
	assert.Equal(t, http.StatusNoContent, headed)
	assert.Empty(t, headBody)
	require.Equal(t, http.StatusOK, listed, "%s", listBody)
	assert.JSONEq(t, `{"roles":[{"id":"`+readerRoleID+`","name":"reader","domain_id":null,"description":null,`+
		`"options":{"immutable":true},"links":{"self":"`+instance.URL+identityPath+`/roles/`+readerRoleID+`"}}],`+
		`"links":{"self":"`+instance.URL+identityPath+rolesPath+`?limit=5","previous":null,"next":null}}`,
		string(listBody))

	revoked, _ := keystoneRequest(t, instance, admin, http.MethodDelete, rolesPath+"/"+readerRoleID, "")
	missing, missingBody := keystoneRequest(t, instance, admin, http.MethodGet, rolesPath+"/"+readerRoleID, "")
	empty, emptyBody := keystoneRequest(t, instance, admin, http.MethodGet, rolesPath, "")

	assert.Equal(t, http.StatusNoContent, revoked)
	assert.Equal(t, http.StatusNotFound, missing)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find role assignment with `+
		`role: `+readerRoleID+`, user or group: `+user+`, project, domain, or system: `+project+`."}}`,
		string(missingBody))
	assert.Equal(t, http.StatusOK, empty)
	assert.Contains(t, string(emptyBody), `"roles":[]`)
}

func TestGophercloudAssignsValidatesAndUnassignsGrants(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createGrantProject(t, instance, admin, "sdk-grant-project", "default")
	user := createGrantUser(t, instance, admin, "sdk-grant-user", "default")
	client := adminIdentityClient(t, instance)

	for _, target := range []roles.AssignOpts{
		{UserID: user, ProjectID: project},
		{UserID: user, DomainID: "default"},
		{UserID: user, System: true},
	} {
		require.NoError(t, roles.Assign(t.Context(), client, readerRoleID, target).ExtractErr(), "%+v", target)
		require.NoError(t, roles.Validate(t.Context(), client, readerRoleID, roles.ValidateOpts(target)).ExtractErr())
		pages, err := roles.ListAssignmentsOnResource(client, roles.ListAssignmentsOnResourceOpts(target)).AllPages(
			t.Context())
		require.NoError(t, err)
		listed, err := roles.ExtractRoles(pages)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, "reader", listed[0].Name)

		require.NoError(t, roles.Unassign(t.Context(), client, readerRoleID, roles.UnassignOpts(target)).ExtractErr())
		err = roles.Validate(t.Context(), client, readerRoleID, roles.ValidateOpts(target)).ExtractErr()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}

func TestDomainGrantScopesTokensToTheDomain(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domainID := createGrantDomain(t, instance, admin, "wire-domain")
	project := createGrantProject(t, instance, admin, "wire-domain-project", domainID)
	manager := createGrantUser(t, instance, admin, "wire-manager", domainID)
	member := createGrantUser(t, instance, admin, "wire-member", domainID)
	scope := `{"domain":{"id":"` + domainID + `"}}`
	before, _, _ := scopedUserToken(t, instance, manager, scope)

	granted, _ := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/"+domainID+"/users/"+manager+"/roles/"+managerRoleID, "")
	status, token, data := scopedUserToken(t, instance, manager, scope)

	assert.Equal(t, http.StatusUnauthorized, before)
	require.Equal(t, http.StatusNoContent, granted)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var issued struct {
		Token struct {
			Domain map[string]string `json:"domain"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &issued))
	assert.Equal(t, map[string]string{"id": domainID, "name": "wire-domain"}, issued.Token.Domain)
	domainsStatus, domainsBody := keystoneRequest(t, instance, token, http.MethodGet, "/auth/domains", "")
	require.Equal(t, http.StatusOK, domainsStatus)
	assert.Contains(t, string(domainsBody), `"id":"`+domainID+`"`)

	memberPath := "/projects/" + project + "/users/" + member + "/roles/"
	delegated, _ := keystoneRequest(t, instance, token, http.MethodPut, memberPath+readerRoleID, "")
	escalated, escalatedBody := keystoneRequest(t, instance, token, http.MethodPut, memberPath+adminRoleID, "")

	assert.Equal(t, http.StatusNoContent, delegated)
	assert.Equal(t, http.StatusForbidden, escalated)
	assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:create_grant"), string(escalatedBody))

	revoked, _ := keystoneRequest(t, instance, admin, http.MethodDelete,
		"/domains/"+domainID+"/users/"+manager+"/roles/"+managerRoleID, "")
	after, _ := keystoneRequest(t, instance, token, http.MethodGet, "/auth/domains", "")
	assert.Equal(t, http.StatusNoContent, revoked)
	assert.Equal(t, http.StatusUnauthorized, after)
}

func TestInheritedGrantsOverTheWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domainID := createGrantDomain(t, instance, admin, "inherit-domain")
	project := createGrantProject(t, instance, admin, "inherit-project", domainID)
	user := createGrantUser(t, instance, admin, "inherit-user", domainID)
	inheritPath := "/OS-INHERIT/domains/" + domainID + "/users/" + user + "/roles"

	granted, grantBody := keystoneRequest(t, instance, admin, http.MethodPut,
		inheritPath+"/"+readerRoleID+"/inherited_to_projects", "")
	checked, _ := keystoneRequest(t, instance, admin, http.MethodHead,
		inheritPath+"/"+readerRoleID+"/inherited_to_projects", "")
	listed, listBody := keystoneRequest(t, instance, admin, http.MethodGet, inheritPath+"/inherited_to_projects", "")
	direct, directBody := keystoneRequest(t, instance, admin, http.MethodGet,
		"/domains/"+domainID+"/users/"+user+"/roles", "")
	projectStatus, _, _ := scopedUserToken(t, instance, user, `{"project":{"id":"`+project+`"}}`)
	domainStatus, _, _ := scopedUserToken(t, instance, user, `{"domain":{"id":"`+domainID+`"}}`)

	require.Equal(t, http.StatusNoContent, granted, "%s", grantBody)
	assert.Equal(t, http.StatusNoContent, checked)
	require.Equal(t, http.StatusOK, listed)
	assert.Contains(t, string(listBody), `"id":"`+readerRoleID+`"`)
	require.Equal(t, http.StatusOK, direct)
	assert.Contains(t, string(directBody), `"roles":[]`)
	assert.Equal(t, http.StatusCreated, projectStatus)
	assert.Equal(t, http.StatusUnauthorized, domainStatus)

	projectInherit := "/OS-INHERIT/projects/" + project + "/users/" + user + "/roles/" + managerRoleID +
		"/inherited_to_projects"
	projectGranted, _ := keystoneRequest(t, instance, admin, http.MethodPut, projectInherit, "")
	projectRevoked, _ := keystoneRequest(t, instance, admin, http.MethodDelete, projectInherit, "")
	assert.Equal(t, http.StatusNoContent, projectGranted)
	assert.Equal(t, http.StatusNoContent, projectRevoked)
}

func TestInheritedGrantsEnforcePolicyBeforeLookups(t *testing.T) {
	instance := startServer(t, "")
	member, _ := issueToken(t, instance, scopedPasswordRequest)
	admin := issueAdminToken(t, instance, "").ID
	path := "/OS-INHERIT/domains/missing/users/missing/roles/missing/inherited_to_projects"

	memberStatus, memberBody := keystoneRequest(t, instance, member, http.MethodPut, path, "")
	adminStatus, adminBody := keystoneRequest(t, instance, admin, http.MethodPut, path, "")
	directStatus, directBody := keystoneRequest(t, instance, member, http.MethodPut,
		"/domains/missing/users/missing/roles/missing", "")

	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:create_grant"), string(memberBody))
	assert.Equal(t, http.StatusNotFound, adminStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find role: missing."}}`,
		string(adminBody))
	assert.Equal(t, http.StatusNotFound, directStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find domain: missing."}}`,
		string(directBody))
}

func TestSystemGrantsOverTheWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, "system-grant-user", "default")
	_, unscoped, _ := scopedUserToken(t, instance, user, `"unscoped"`)
	systemPath := "/system/users/" + user + "/roles/" + readerRoleID

	granted, _ := keystoneRequest(t, instance, admin, http.MethodPut, systemPath, "")
	authStatus, authBody := keystoneRequest(t, instance, unscoped, http.MethodGet, "/auth/system", "")
	status, token, data := scopedUserToken(t, instance, user, `{"system":{"all":true}}`)
	readerCreate, readerBody := keystoneRequest(t, instance, token, http.MethodPut,
		"/system/users/"+user+"/roles/"+managerRoleID, "")
	readerList, _ := keystoneRequest(t, instance, token, http.MethodGet, "/system/users/"+user+"/roles", "")

	require.Equal(t, http.StatusNoContent, granted)
	require.Equal(t, http.StatusOK, authStatus)
	assert.JSONEq(t, `{"system":[{"all":true}],"links":{"self":"`+instance.URL+identityPath+`/auth/system"}}`,
		string(authBody))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	assert.Contains(t, string(data), `"system":{"all":true}`)
	assert.Equal(t, http.StatusForbidden, readerCreate)
	assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, "identity:create_system_grant_for_user"), string(readerBody))
	assert.Equal(t, http.StatusOK, readerList)

	revoked, _ := keystoneRequest(t, instance, admin, http.MethodDelete, systemPath, "")
	repeat, repeatBody := keystoneRequest(t, instance, admin, http.MethodDelete, systemPath, "")
	assert.Equal(t, http.StatusNoContent, revoked)
	assert.Equal(t, http.StatusNotFound, repeat)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find role assignment with `+
		`role: `+readerRoleID+`, user or group: `+user+`, project, domain, or system: system."}}`, string(repeatBody))
	invalidated, _ := keystoneRequest(t, instance, token, http.MethodGet, "/auth/system", "")
	assert.Equal(t, http.StatusUnauthorized, invalidated)
}

func TestGroupGrantRoutesLookUpTheGroup(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, path := range []string{
		"/projects/" + bootstrapProjectID + "/groups/missing/roles/" + readerRoleID,
		"/domains/default/groups/missing/roles/" + readerRoleID,
		"/system/groups/missing/roles/" + readerRoleID,
	} {
		t.Run(path, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, "")

			assert.Equal(t, http.StatusNotFound, status)
			assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find group: missing."}}`,
				string(data))
		})
	}
}

func TestGroupGrantsReachMembersOverTheWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createGrantProject(t, instance, admin, "group-grant-project", "default")
	user := createGrantUser(t, instance, admin, "group-grant-user", "default")
	group := createWireGroup(t, instance, admin, `{"group":{"name":"group-grant"}}`)["id"].(string)
	joined, _ := keystoneRequest(t, instance, admin, http.MethodPut, "/groups/"+group+"/users/"+user, "")
	require.Equal(t, http.StatusNoContent, joined)
	grantPath := "/projects/" + project + "/groups/" + group + "/roles/" + readerRoleID
	scope := `{"project":{"id":"` + project + `"}}`

	granted, _ := keystoneRequest(t, instance, admin, http.MethodPut, grantPath, "")
	checked, _ := keystoneRequest(t, instance, admin, http.MethodHead, grantPath, "")
	listed, listBody := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+project+"/groups/"+group+"/roles", "")
	userList, userListBody := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+project+"/users/"+user+"/roles", "")
	status, token, data := scopedUserToken(t, instance, user, scope)

	require.Equal(t, http.StatusNoContent, granted)
	assert.Equal(t, http.StatusNoContent, checked)
	require.Equal(t, http.StatusOK, listed)
	assert.Contains(t, string(listBody), `"id":"`+readerRoleID+`"`)
	require.Equal(t, http.StatusOK, userList)
	assert.Contains(t, string(userListBody), `"roles":[]`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	revoked, _ := keystoneRequest(t, instance, admin, http.MethodDelete, grantPath, "")
	after, _ := keystoneRequest(t, instance, token, http.MethodGet, "/auth/projects", "")
	refused, _, _ := scopedUserToken(t, instance, user, scope)

	assert.Equal(t, http.StatusNoContent, revoked)
	assert.Equal(t, http.StatusUnauthorized, after)
	assert.Equal(t, http.StatusUnauthorized, refused)
}

func TestDomainSpecificRoleGrantsMatchTheTargetDomain(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domainID := createGrantDomain(t, instance, admin, "role-domain")
	project := createGrantProject(t, instance, admin, "role-domain-project", domainID)
	user := createGrantUser(t, instance, admin, "role-domain-user", domainID)
	role := createRoleOverWire(t, instance, admin,
		fmt.Sprintf(`{"role":{"name":"domain-role","domain_id":%q}}`, domainID))["id"].(string)

	foreignProject, foreignBody := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+bootstrapProjectID+"/users/"+user+"/roles/"+role, "")
	foreignDomain, foreignDomainBody := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/default/users/"+user+"/roles/"+role, "")
	system, systemBody := keystoneRequest(t, instance, admin, http.MethodPut,
		"/system/users/"+user+"/roles/"+role, "")
	matching, _ := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+project+"/users/"+user+"/roles/"+role, "")

	assert.Equal(t, http.StatusForbidden, foreignProject)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"Project `+bootstrapProjectID+
		` must be in the same domain as the role `+role+` being assigned."}}`, string(foreignBody))
	assert.Equal(t, http.StatusForbidden, foreignDomain)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"Domain default`+
		` must be in the same domain as the role `+role+` being assigned."}}`, string(foreignDomainBody))
	assert.Equal(t, http.StatusBadRequest, system)
	assert.JSONEq(t, badRequestBody("Role "+role+" is a domain-specific role. Unable to use a domain-specific "+
		"role in a system assignment."), string(systemBody))
	assert.Equal(t, http.StatusNoContent, matching)
}
