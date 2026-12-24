package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const (
	adminTokenControlPath = "/_sandstack/identity/admin-token"
	resetControlPath      = "/_sandstack/reset"
	controlUsername       = "control-reader"
	controlPassword       = "control-test-password"
	controlProjectName    = "control-test-project"
	bootstrapAdminUserID  = "7f3c2a1b9d8e4f6a8b0c1d2e3f4a5b6c"
	bootstrapProjectID    = "d0c1b2a39e8f4c7d8b6a5f4e3d2c1b0a"
	memberRoleID          = "4fdb10632d69421daf2048a40930eccb"
)

var (
	adminHeaders       = map[string]string{"X-SandStack-Admin-Token": adminToken}
	keystoneID         = regexp.MustCompile(`^[0-9a-f]{32}$`)
	controlFixtureBody = fixtureSpec{username: controlUsername, password: controlPassword, project: controlProjectName}
)

type fixtureSpec struct {
	username string
	password string
	project  string
}

type fixtureControlView struct {
	UserID    string
	ProjectID string
}

type adminTokenView struct {
	ID        string `json:"id"`
	ExpiresAt string `json:"expires_at"`
	User      struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Domain struct {
			ID string `json:"id"`
		} `json:"domain"`
	} `json:"user"`
	Project *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	System *struct {
		All bool `json:"all"`
	} `json:"system"`
	Roles []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"roles"`
}

func issueAdminToken(t *testing.T, instance *httptest.Server, body string) adminTokenView {
	t.Helper()
	status, headers, data := request(t, instance, http.MethodPost, adminTokenControlPath, body, adminHeaders)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	requireJSON(t, headers)
	var issued struct {
		Token adminTokenView `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &issued))
	require.Equal(t, issued.Token.ID, headers.Get("X-Subject-Token"))
	return issued.Token
}

func keystoneRequest(
	t *testing.T, instance *httptest.Server, token, method, path, body string,
) (int, []byte) {
	t.Helper()
	status, _, data := request(t, instance, method, identityPath+path, body, map[string]string{"X-Auth-Token": token})
	return status, data
}

func createControlFixture(t *testing.T, instance *httptest.Server, spec fixtureSpec) fixtureControlView {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		fmt.Sprintf(`{"project":{"name":%q,"domain_id":"default"}}`, spec.project))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var project struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &project))
	status, data = keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		fmt.Sprintf(`{"user":{"name":%q,"domain_id":"default","password":%q}}`, spec.username, spec.password))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var user struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &user))
	status, data = keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+project.Project.ID+"/users/"+user.User.ID+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	return fixtureControlView{UserID: user.User.ID, ProjectID: project.Project.ID}
}

func removeControlFixture(t *testing.T, instance *httptest.Server, created fixtureControlView) {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodDelete, "/users/"+created.UserID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, data = keystoneRequest(t, instance, admin, http.MethodDelete, "/projects/"+created.ProjectID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
}

func controlAuthOptions(instance *httptest.Server) gophercloud.AuthOptions {
	options := authOptions(instance)
	options.Username = controlUsername
	options.Password = controlPassword
	options.Scope = &gophercloud.AuthScope{ProjectName: controlProjectName, DomainName: "Default"}
	return options
}

func adminRoleNames(token adminTokenView) []string {
	names := make([]string, 0, len(token.Roles))
	for _, role := range token.Roles {
		names = append(names, role.Name)
	}
	return names
}

func TestAdminTokenControlIssuesBootstrapAdminTokens(t *testing.T) {
	instance := startServer(t, "")

	project := issueAdminToken(t, instance, "")
	explicit := issueAdminToken(t, instance, `{"scope":"project"}`)
	system := issueAdminToken(t, instance, `{"scope":"system"}`)

	for _, token := range []adminTokenView{project, explicit, system} {
		assert.Equal(t, bootstrapAdminUserID, token.User.ID)
		assert.Equal(t, "admin", token.User.Name)
		assert.Equal(t, "default", token.User.Domain.ID)
		assert.ElementsMatch(t, []string{"admin", "manager", "member", "reader"}, adminRoleNames(token))
		assert.NotEmpty(t, token.ExpiresAt)
	}
	require.NotNil(t, project.Project)
	assert.Equal(t, bootstrapProjectID, project.Project.ID)
	assert.Equal(t, "admin", project.Project.Name)
	assert.Nil(t, project.System)
	require.NotNil(t, system.System)
	assert.True(t, system.System.All)
	assert.Nil(t, system.Project)
	status, data := keystoneRequest(t, instance, system.ID, http.MethodGet, "/auth/system", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, string(data), `"system":[{"all":true}]`)
}

func TestAdminTokenControlValidatesThroughKeystone(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "")
	member := authenticate(t, instance)

	status, _, data := request(t, instance, http.MethodGet, identityPath+"/auth/tokens", "", map[string]string{
		"X-Auth-Token": admin.ID, "X-Subject-Token": member.Token(),
	})

	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, string(data), `"name":"`+username+`"`)
	status, _, data = request(t, instance, http.MethodGet, identityPath+"/auth/tokens", "", map[string]string{
		"X-Auth-Token": member.Token(), "X-Subject-Token": admin.ID,
	})
	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	assert.Contains(t, string(data), "identity:validate_token")
}

func TestAdminTokenControlRequiresTheControlToken(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	credentials := map[string][]string{
		"missing":       nil,
		"wrong":         {"wrong-admin-token"},
		"project token": {provider.Token()},
		"repeated":      {adminToken, adminToken},
	}
	for name, values := range credentials {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				t.Context(), http.MethodPost, instance.URL+adminTokenControlPath, strings.NewReader(""),
			)
			require.NoError(t, err)
			for _, value := range values {
				req.Header.Add("X-SandStack-Admin-Token", value)
			}

			response, err := instance.Client().Do(req)

			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			assert.Equal(t, http.StatusUnauthorized, response.StatusCode)
			assert.Empty(t, response.Header.Get("X-Subject-Token"))
		})
	}
}

func TestAdminTokenControlRejectsInvalidBodies(t *testing.T) {
	instance := startServer(t, "")
	for name, body := range map[string]string{
		"malformed":     `{"scope":`,
		"unknown scope": `{"scope":"domain"}`,
		"unknown field": `{"scope":"system","user":"admin"}`,
		"trailing data": `{"scope":"system"}{}`,
		"not an object": `"system"`,
	} {
		t.Run(name, func(t *testing.T) {
			status, headers, data := request(t, instance, http.MethodPost, adminTokenControlPath, body, adminHeaders)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.Empty(t, headers.Get("X-Subject-Token"))
		})
	}
}

func TestFixtureControlIsRemoved(t *testing.T) {
	instance := startServer(t, "")

	status, _, _ := request(t, instance, http.MethodGet, "/_sandstack/identity/fixtures", "", adminHeaders)

	assert.Equal(t, http.StatusNotFound, status)
}

func TestBootstrapAdminAuthenticatesWithConfiguredPassword(t *testing.T) {
	config := testConfig("")
	config.AdminPassword = "bootstrap-admin-password"
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	options := authOptions(instance)
	options.Username = "admin"
	options.Password = config.AdminPassword
	options.Scope = &gophercloud.AuthScope{ProjectName: "admin", DomainName: "Default"}

	provider, err := openstack.AuthenticatedClient(t.Context(), options)

	require.NoError(t, err)
	result, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	assert.Equal(t, bootstrapProjectID, project.ID)
}

func TestBootstrapAdminHasNoPasswordByDefault(t *testing.T) {
	instance := startServer(t, "")
	options := authOptions(instance)
	options.Username = "admin"
	options.Password = adminToken
	options.Scope = &gophercloud.AuthScope{ProjectName: "admin", DomainName: "Default"}

	_, err := openstack.AuthenticatedClient(t.Context(), options)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
}

func TestServerRejectsConfigurationCollidingWithBootstrap(t *testing.T) {
	tests := map[string]func(*server.Config){
		"admin username":        func(c *server.Config) { c.Username = "admin" },
		"admin project":         func(c *server.Config) { c.ProjectName = "admin" },
		"admin password reused": func(c *server.Config) { c.AdminPassword = adminToken },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			config := testConfig("")
			change(&config)

			_, err := server.New(config)

			assert.Error(t, err)
		})
	}
}

func TestGophercloudUsesCreatedIdentityUntilRemoved(t *testing.T) {
	instance := startServer(t, "")
	created := createControlFixture(t, instance, controlFixtureBody)
	endpoints := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}

	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	result, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	user, err := result.ExtractUser()
	require.NoError(t, err)
	assert.Regexp(t, keystoneID, created.ProjectID)
	assert.Regexp(t, keystoneID, created.UserID)
	assert.Equal(t, created.ProjectID, project.ID)
	assert.Equal(t, controlProjectName, project.Name)
	assert.Equal(t, created.UserID, user.ID)
	identity := identityClient(t, provider, instance.URL)
	pages, err := projects.ListAvailable(identity).AllPages(t.Context())
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	require.Len(t, available, 1)
	assert.Equal(t, created.ProjectID, available[0].ID)
	assert.Equal(t, "default", available[0].DomainID)
	serviceCatalog, err := result.ExtractServiceCatalog()
	require.NoError(t, err)
	assertGophercloudCatalogProject(t, serviceCatalog.Entries, instance.URL, created.ProjectID)

	volumeClient, err := openstack.NewBlockStorageV3(provider, endpoints)
	require.NoError(t, err)
	volume, err := volumes.Create(
		t.Context(), volumeClient, volumes.CreateOpts{Name: "control-volume", Size: 1}, nil,
	).Extract()
	require.NoError(t, err)
	primaryVolumes, err := openstack.NewBlockStorageV3(authenticate(t, instance), endpoints)
	require.NoError(t, err)
	_, err = volumes.Get(t.Context(), primaryVolumes, volume.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	removeControlFixture(t, instance, created)

	_, err = volumes.Get(t.Context(), volumeClient, volume.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	_, err = catalog.List(identity).AllPages(t.Context())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
}

func TestRevokedGrantInvalidatesDependentTokens(t *testing.T) {
	instance := startServer(t, "")
	created := createControlFixture(t, instance, controlFixtureBody)
	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	identity := identityClient(t, provider, instance.URL)
	checkClientCatalog(t, identity, instance.URL)
	admin := issueAdminToken(t, instance, "").ID

	status, data := keystoneRequest(t, instance, admin, http.MethodDelete,
		"/projects/"+created.ProjectID+"/users/"+created.UserID+"/roles/"+memberRoleID, "")

	require.Equal(t, http.StatusNoContent, status, "%s", data)
	assertClientUnauthorized(t, identity)
	status, _, data = request(t, instance, http.MethodGet, identityPath+"/auth/tokens", "", map[string]string{
		"X-Auth-Token": admin, "X-Subject-Token": provider.Token(),
	})
	assert.Equal(t, http.StatusNotFound, status)
	assert.Contains(t, string(data), "Could not find token: "+provider.Token()+".")
	_, err = openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
}

func TestCreatedIdentitiesGetNewIDsAfterRemoval(t *testing.T) {
	instance := startServer(t, "")
	first := createControlFixture(t, instance, controlFixtureBody)
	removeControlFixture(t, instance, first)

	next := createControlFixture(t, instance, controlFixtureBody)

	assert.NotEqual(t, first.UserID, next.UserID)
	assert.NotEqual(t, first.ProjectID, next.ProjectID)
	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	checkClientCatalog(t, identityClient(t, provider, instance.URL), instance.URL)
}

func TestResetRemovesCreatedIdentitiesAndRerunsBootstrap(t *testing.T) {
	instance := startServer(t, "")
	created := createControlFixture(t, instance, controlFixtureBody)
	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	identity := identityClient(t, provider, instance.URL)
	admin := issueAdminToken(t, instance, "").ID

	status, _, body := request(t, instance, http.MethodPost, resetControlPath, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assertClientUnauthorized(t, identity)
	_, err = openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/projects/"+created.ProjectID, "")
	assert.Equal(t, http.StatusUnauthorized, status, "%s", data)
	fresh := issueAdminToken(t, instance, "").ID
	status, data = keystoneRequest(t, instance, fresh, http.MethodGet, "/projects/"+created.ProjectID, "")
	assert.Equal(t, http.StatusNotFound, status, "%s", data)
	status, data = keystoneRequest(t, instance, fresh, http.MethodGet, "/projects/"+bootstrapProjectID, "")
	assert.Equal(t, http.StatusOK, status, "%s", data)
	checkClientCatalog(t, identityClient(t, authenticate(t, instance), instance.URL), instance.URL)
	createControlFixture(t, instance, controlFixtureBody)
}
