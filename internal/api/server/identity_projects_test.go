package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const authProjectsPath = identityPath + "/auth/projects"

func tokenProjectID(t *testing.T, provider *gophercloud.ProviderClient) string {
	t.Helper()
	result, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	require.NotEmpty(t, project.ID)
	return project.ID
}

func TestGophercloudListsOnlyOwnProjects(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryClient := identityClient(t, primary, instance.URL)
	secondClient := identityClient(t, second, instance.URL)
	clients := map[string]struct {
		client    *gophercloud.ServiceClient
		userID    string
		projectID string
		name      string
	}{
		"primary": {primaryClient, tokenUserID(t, primary), tokenProjectID(t, primary), projectName},
		"second":  {secondClient, tokenUserID(t, second), tokenProjectID(t, second), secondProjectName},
	}
	for name, fixture := range clients {
		t.Run(name, func(t *testing.T) {
			availablePages, availableErr := projects.ListAvailable(fixture.client).AllPages(t.Context())
			userPages, userErr := users.ListProjects(fixture.client, fixture.userID).AllPages(t.Context())

			require.NoError(t, availableErr)
			require.NoError(t, userErr)
			available, err := projects.ExtractProjects(availablePages)
			require.NoError(t, err)
			owned, err := projects.ExtractProjects(userPages)
			require.NoError(t, err)
			expected := projects.Project{
				ID:       fixture.projectID,
				Name:     fixture.name,
				DomainID: "default",
				Enabled:  true,
				ParentID: "default",
				Tags:     []string{},
				Extra: map[string]any{"links": map[string]any{
					"self": instance.URL + identityPath + "/projects/" + fixture.projectID,
				}},
				Options: map[projects.Option]any{},
			}
			require.Len(t, available, 1)
			assert.Equal(t, expected, available[0])
			assert.Equal(t, available, owned)
		})
	}

	_, err := users.ListProjects(primaryClient, clients["second"].userID).AllPages(t.Context())

	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

// https://docs.openstack.org/api-ref/identity/v3/#get-available-project-scopes
// https://docs.openstack.org/api-ref/identity/v3/#list-projects-for-user
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L119-L150
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L385-L401
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/project.py#L43-L57
func TestProjectListWire(t *testing.T) {
	const publicOrigin = "https://identity.example.test"
	instance := startServerWithSecondFixture(t, publicOrigin)
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryUserID := tokenUserID(t, primary)
	primaryProjectID := tokenProjectID(t, primary)
	secondUserID := tokenUserID(t, second)
	auth := map[string]string{"X-Auth-Token": primary.Token()}
	userProjectsPath := identityPath + "/users/" + primaryUserID + "/projects"
	projectsBody := func(self string) string {
		return fmt.Sprintf(`{
  "projects":[{
    "id":%[1]q,
    "name":%[2]q,
    "domain_id":"default",
    "description":"",
    "enabled":true,
    "parent_id":"default",
    "is_domain":false,
    "tags":[],
    "options":{},
    "links":{"self":%[3]q}
  }],
  "links":{"self":%[4]q,"previous":null,"next":null}
}`, primaryProjectID, projectName, publicOrigin+identityPath+"/projects/"+primaryProjectID, publicOrigin+self)
	}

	listed := map[string]string{
		authProjectsPath: authProjectsPath,
		userProjectsPath: userProjectsPath,
		userProjectsPath + "?name=" + projectName:            userProjectsPath + "?name=" + projectName,
		userProjectsPath + "?enabled=true&domain_id=default": userProjectsPath + "?enabled=true&domain_id=default",
	}
	for path, self := range listed {
		t.Run(path, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, path, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, projectsBody(self), string(body))
		})
	}

	filtered := []string{"?name=other", "?enabled=false", "?domain_id=other"}
	for _, query := range filtered {
		t.Run(query, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, userProjectsPath+query, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"projects":[],"links":{"self":%q,"previous":null,"next":null}}`,
				publicOrigin+userProjectsPath+query), string(body))
		})
	}

	refused := map[string]string{
		"another user": secondUserID,
		"unknown user": "00000000000000000000000000000000",
	}
	for name, userID := range refused {
		t.Run(name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet,
				identityPath+"/users/"+userID+"/projects", "", auth)

			require.Equal(t, http.StatusForbidden, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"error":{
  "code":403,
  "title":"Forbidden",
  "message":"You are not authorized to perform the requested action: identity:list_user_projects."
}}`, string(body))
		})
	}

	unauthenticated := map[string]map[string]string{
		"missing token": nil,
		"invalid token": {"X-Auth-Token": "invalid"},
	}
	for name, headers := range unauthenticated {
		for _, path := range []string{authProjectsPath, userProjectsPath} {
			t.Run(name+" "+path, func(t *testing.T) {
				status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)

				require.Equal(t, http.StatusUnauthorized, status, "%s", body)
				assert.Equal(t, `Keystone uri="`+publicOrigin+identityPath+`"`,
					responseHeaders.Get("WWW-Authenticate"))
				assert.JSONEq(t, `{"error":{
  "code":401,
  "title":"Unauthorized",
  "message":"The request you have made requires authentication."
}}`, string(body))
			})
		}
	}

	status, _, body := request(t, instance, http.MethodHead, authProjectsPath, "", auth)

	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, body)
}
