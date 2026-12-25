package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type assignmentFixture struct {
	instance *httptest.Server
	admin    string
	domain   string
	project  string
	user     string
	group    string
}

func newAssignmentFixture(t *testing.T) assignmentFixture {
	t.Helper()
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domainID := createGrantDomain(t, instance, admin, "assignment-domain")
	fixture := assignmentFixture{
		instance: instance,
		admin:    admin,
		domain:   domainID,
		project:  createGrantProject(t, instance, admin, "assignment-project", domainID),
		user:     createGrantUser(t, instance, admin, "assignment-user", domainID),
		group: createGrantResource(t, instance, admin, "group",
			fmt.Sprintf(`{"group":{"name":"assignment-group","domain_id":%q}}`, domainID)),
	}
	for _, path := range []string{
		"/groups/" + fixture.group + "/users/" + fixture.user,
		"/projects/" + fixture.project + "/groups/" + fixture.group + "/roles/" + memberRoleID,
		"/OS-INHERIT/domains/" + domainID + "/users/" + fixture.user + "/roles/" + readerRoleID +
			"/inherited_to_projects",
		"/system/users/" + fixture.user + "/roles/" + readerRoleID,
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, "")
		require.Equal(t, http.StatusNoContent, status, "%s %s", path, data)
	}
	return fixture
}

func (f assignmentFixture) url(path string) string {
	return f.instance.URL + identityPath + path
}

func (f assignmentFixture) list(t *testing.T, token, query string) (int, string) {
	t.Helper()
	status, data := keystoneRequest(t, f.instance, token, http.MethodGet, "/role_assignments"+query, "")
	return status, string(data)
}

func (f assignmentFixture) collection(query string, assignments ...string) string {
	return `{"role_assignments":[` + strings.Join(assignments, ",") + `],"links":{"self":"` +
		f.url("/role_assignments"+query) + `","previous":null,"next":null}}`
}

func TestRoleAssignmentsListDirectAssignmentsOverTheWire(t *testing.T) {
	f := newAssignmentFixture(t)
	groupQuery := "?group.id=" + f.group
	inheritedQuery := "?user.id=" + f.user + "&scope.OS-INHERIT:inherited_to=projects"

	groupStatus, groupBody := f.list(t, f.admin, groupQuery)
	inheritedStatus, inheritedBody := f.list(t, f.admin, inheritedQuery)
	headStatus, headData := keystoneRequest(t, f.instance, f.admin, http.MethodHead, "/role_assignments"+groupQuery, "")

	require.Equal(t, http.StatusOK, groupStatus, groupBody)
	assert.JSONEq(t, f.collection(groupQuery,
		`{"scope":{"project":{"id":"`+f.project+`"}},"group":{"id":"`+f.group+`"},"role":{"id":"`+memberRoleID+`"},`+
			`"links":{"assignment":"`+f.url("/projects/"+f.project+"/groups/"+f.group+"/roles/"+memberRoleID)+`"}}`,
	), groupBody)
	require.Equal(t, http.StatusOK, inheritedStatus, inheritedBody)
	assert.JSONEq(t, f.collection(inheritedQuery,
		`{"scope":{"domain":{"id":"`+f.domain+`"},"OS-INHERIT:inherited_to":"projects"},"user":{"id":"`+f.user+`"},`+
			`"role":{"id":"`+readerRoleID+`"},"links":{"assignment":"`+
			f.url("/OS-INHERIT/domains/"+f.domain+"/users/"+f.user+"/roles/"+readerRoleID+"/inherited_to_projects")+
			`"}}`,
		`{"scope":{"system":{"all":true}},"user":{"id":"`+f.user+`"},"role":{"id":"`+readerRoleID+`"},`+
			`"links":{"assignment":"`+f.url("/system/users/"+f.user+"/roles/"+readerRoleID)+`"}}`,
	), inheritedBody)
	assert.Equal(t, http.StatusOK, headStatus)
	assert.Empty(t, headData)
}

func TestRoleAssignmentsExpandEffectiveAssignmentsWithNamesOverTheWire(t *testing.T) {
	f := newAssignmentFixture(t)
	query := "?scope.project.id=" + f.project + "&effective&include_names"
	project := `"project":{"id":"` + f.project + `","name":"assignment-project",` +
		`"domain":{"id":"` + f.domain + `","name":"assignment-domain"}}`
	user := `"user":{"id":"` + f.user + `","name":"assignment-user",` +
		`"domain":{"id":"` + f.domain + `","name":"assignment-domain"}}`
	membership := `"membership":"` + f.url("/groups/"+f.group+"/users/"+f.user) + `"`

	status, body := f.list(t, f.admin, query)

	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, f.collection(query,
		`{"scope":{`+project+`},`+user+`,"role":{"id":"`+memberRoleID+`","name":"member"},"links":{`+membership+
			`,"assignment":"`+f.url("/projects/"+f.project+"/groups/"+f.group+"/roles/"+memberRoleID)+`"}}`,
		`{"scope":{`+project+`,"OS-INHERIT:inherited_to":"projects"},`+user+`,`+
			`"role":{"id":"`+readerRoleID+`","name":"reader"},"links":{"assignment":"`+
			f.url("/OS-INHERIT/domains/"+f.domain+"/users/"+f.user+"/roles/"+readerRoleID+"/inherited_to_projects")+
			`"}}`,
		`{"scope":{`+project+`},`+user+`,"role":{"id":"`+readerRoleID+`","name":"reader"},"links":{`+membership+
			`,"assignment":"`+f.url("/projects/"+f.project+"/groups/"+f.group+"/roles/"+memberRoleID)+`",`+
			`"prior_role":"`+f.url("/prior_role/"+readerRoleID+"/implies/"+memberRoleID)+`"}}`,
	), body)
}

func TestRoleAssignmentsValidateFiltersOverTheWire(t *testing.T) {
	f := newAssignmentFixture(t)
	member, _ := issueToken(t, f.instance, scopedPasswordRequest)

	for _, test := range []struct {
		name, token, query string
		status             int
		message            string
	}{
		{"user and group", f.admin, "?user.id=a&group.id=b", http.StatusBadRequest,
			`ImmutableMultiDict([('user.id', 'a'), ('group.id', 'b')]) is valid under each of ` +
				`{'required': ['group.id']}, {'required': ['user.id']}`},
		{"anonymous schema", "", "?group.id=b&user.id=a", http.StatusBadRequest,
			`ImmutableMultiDict([('group.id', 'b'), ('user.id', 'a')]) is valid under each of ` +
				`{'required': ['group.id']}, {'required': ['user.id']}`},
		{"subtree without project", f.admin, "?include_subtree=0", http.StatusBadRequest,
			`'scope.project.id' is a dependency of 'include_subtree'`},
		{"bad project id", f.admin, "?scope.project.id=bad!&include_subtree", http.StatusBadRequest,
			`Invalid input for field/attribute scope.project.id. Value: bad!. 'bad!' does not match ` +
				`'^[a-zA-Z0-9-]+$'`},
		{"domain and project", f.admin, "?scope.domain.id=d&scope.project.id=p", http.StatusBadRequest,
			"Specify a domain or project, not both"},
		{"effective group", f.admin, "?group.id=g&effective=false", http.StatusBadRequest,
			"Combining effective and group filter will always result in an empty list."},
		{"effective inherited domain", f.admin,
			"?scope.domain.id=d&effective&scope.OS-INHERIT:inherited_to=projects", http.StatusBadRequest,
			"Combining effective, domain and inherited filters will always result in an empty list."},
		{"member refused before validation", member, "?scope.domain.id=d&scope.project.id=p", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:list_role_assignments."},
		{"member tree refused", member, "?scope.project.id=" + f.project + "&include_subtree", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:list_role_assignments_for_tree."},
		{"tree project looked up first", member, "?scope.project.id=missing&include_subtree", http.StatusNotFound,
			"Could not find project: missing."},
		{"effective project looked up", f.admin, "?scope.project.id=missing&effective", http.StatusNotFound,
			"Could not find project: missing."},
		{"anonymous", "", "?user.id=x", http.StatusUnauthorized,
			"The request you have made requires authentication."},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{}
			if test.token != "" {
				headers["X-Auth-Token"] = test.token
			}
			status, _, body := request(t, f.instance, http.MethodGet, identityPath+"/role_assignments"+test.query,
				"", headers)

			assert.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
				test.status, http.StatusText(test.status), test.message), string(body))
		})
	}
}

func TestRoleAssignmentsForDomainReadersOverTheWire(t *testing.T) {
	f := newAssignmentFixture(t)
	reader := createGrantUser(t, f.instance, f.admin, "assignment-reader", f.domain)
	status, data := keystoneRequest(t, f.instance, f.admin, http.MethodPut,
		"/domains/"+f.domain+"/users/"+reader+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, f.instance, reader, `{"domain":{"id":"`+f.domain+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	listStatus, body := f.list(t, token, "?user.id="+f.user)
	treeStatus, treeBody := f.list(t, token, "?scope.project.id="+f.project+"&include_subtree")

	require.Equal(t, http.StatusOK, listStatus, body)
	assert.JSONEq(t, f.collection("?user.id="+f.user,
		`{"scope":{"domain":{"id":"`+f.domain+`"},"OS-INHERIT:inherited_to":"projects"},"user":{"id":"`+f.user+`"},`+
			`"role":{"id":"`+readerRoleID+`"},"links":{"assignment":"`+
			f.url("/OS-INHERIT/domains/"+f.domain+"/users/"+f.user+"/roles/"+readerRoleID+"/inherited_to_projects")+
			`"}}`,
	), body)
	require.Equal(t, http.StatusOK, treeStatus, treeBody)
	assert.Contains(t, treeBody, `"group":{"id":"`+f.group+`"}`)
}

func TestGophercloudListsRoleAssignments(t *testing.T) {
	f := newAssignmentFixture(t)
	client := adminIdentityClient(t, f.instance)
	effective, names := true, true

	pages, err := roles.ListAssignments(client, roles.ListAssignmentsOpts{
		UserID: f.user, ScopeSystem: "all", IncludeNames: &names,
	}).AllPages(t.Context())
	require.NoError(t, err)
	system, err := roles.ExtractRoleAssignments(pages)
	require.NoError(t, err)
	pages, err = roles.ListAssignments(client, roles.ListAssignmentsOpts{
		UserID: f.user, Effective: &effective,
	}).AllPages(t.Context())
	require.NoError(t, err)
	expanded, err := roles.ExtractRoleAssignments(pages)
	require.NoError(t, err)

	require.Len(t, system, 1)
	assert.Equal(t, "reader", system[0].Role.Name)
	assert.Equal(t, "assignment-user", system[0].User.Name)
	require.NotNil(t, system[0].Scope.System)
	assert.True(t, system[0].Scope.System.All)
	roleIDs := make([]string, 0, len(expanded))
	for _, assignment := range expanded {
		assert.Equal(t, f.user, assignment.User.ID)
		assert.Equal(t, f.project, assignment.Scope.Project.ID)
		roleIDs = append(roleIDs, assignment.Role.ID)
	}
	assert.ElementsMatch(t, []string{memberRoleID, readerRoleID, readerRoleID}, roleIDs)
}

func TestEffectiveListingsRefuseAnUnknownUserOverTheWire(t *testing.T) {
	f := newAssignmentFixture(t)

	projectsStatus, projectsBody := keystoneRequest(t, f.instance, f.admin, http.MethodGet,
		"/users/unknown-user/projects", "")
	effectiveStatus, effectiveBody := f.list(t, f.admin, "?effective&user.id=unknown-user")
	directStatus, directBody := f.list(t, f.admin, "?user.id=unknown-user")

	assert.Equal(t, http.StatusNotFound, projectsStatus, string(projectsBody))
	assert.Equal(t, http.StatusNotFound, effectiveStatus, effectiveBody)
	assert.Equal(t, http.StatusOK, directStatus, directBody)
}
