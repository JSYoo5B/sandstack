package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fixturesPath        = "/_sandstack/identity/fixtures"
	controlUsername     = "control-reader"
	controlPassword     = "control-test-password"
	controlProjectName  = "control-test-project"
	resetControlPath    = "/_sandstack/reset"
	invalidFixtureError = "Request body must be a JSON object with a fixture username, password, and project_name\n"
)

var (
	adminHeaders       = map[string]string{"X-SandStack-Admin-Token": adminToken}
	keystoneID         = regexp.MustCompile(`^[0-9a-f]{32}$`)
	controlFixtureBody = fixtureBody(controlUsername, controlPassword, controlProjectName)
)

type fixtureControlView struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	DomainID    string `json:"domain_id"`
	Configured  bool   `json:"configured"`
}

func fixtureBody(username, secret, project string) string {
	return fmt.Sprintf(`{"fixture":{"username":%q,"password":%q,"project_name":%q}}`, username, secret, project)
}

func createControlFixture(t *testing.T, instance *httptest.Server, body string) fixtureControlView {
	t.Helper()
	status, headers, data := request(t, instance, http.MethodPost, fixturesPath, body, adminHeaders)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	requireJSON(t, headers)
	var created struct {
		Fixture fixtureControlView `json:"fixture"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Fixture
}

func listControlFixtures(t *testing.T, instance *httptest.Server) []fixtureControlView {
	t.Helper()
	status, headers, data := request(t, instance, http.MethodGet, fixturesPath, "", adminHeaders)
	require.Equal(t, http.StatusOK, status, "%s", data)
	requireJSON(t, headers)
	var listed struct {
		Fixtures []fixtureControlView `json:"fixtures"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	return listed.Fixtures
}

func controlAuthOptions(instance *httptest.Server) gophercloud.AuthOptions {
	options := authOptions(instance)
	options.Username = controlUsername
	options.Password = controlPassword
	options.Scope = &gophercloud.AuthScope{ProjectName: controlProjectName, DomainName: "Default"}
	return options
}

func TestFixtureControlCreatesListsAndRemovesFixtures(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	configured := listControlFixtures(t, instance)
	require.Len(t, configured, 2)

	created := createControlFixture(t, instance, controlFixtureBody)

	assert.Regexp(t, keystoneID, created.UserID)
	assert.Regexp(t, keystoneID, created.ProjectID)
	assert.NotEqual(t, created.UserID, created.ProjectID)
	assert.Equal(t, fixtureControlView{
		UserID: created.UserID, Username: controlUsername,
		ProjectID: created.ProjectID, ProjectName: controlProjectName,
		DomainID: "default", Configured: false,
	}, created)
	listed := listControlFixtures(t, instance)
	assert.Equal(t, append(configured, created), listed)
	assert.Equal(t, username, listed[0].Username)
	assert.Equal(t, projectName, listed[0].ProjectName)
	assert.True(t, listed[0].Configured)
	assert.Equal(t, secondUsername, listed[1].Username)
	assert.True(t, listed[1].Configured)
	status, _, body := request(t, instance, http.MethodGet, fixturesPath, "", adminHeaders)
	require.Equal(t, http.StatusOK, status)
	assert.NotContains(t, string(body), controlPassword)
	assert.NotContains(t, string(body), secondPassword)

	status, _, body = request(t, instance, http.MethodDelete, fixturesPath+"/"+created.UserID, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, configured, listControlFixtures(t, instance))
	status, _, body = request(t, instance, http.MethodDelete, fixturesPath+"/"+created.UserID, "", adminHeaders)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "Fixture not found\n", string(body))
}

func TestFixtureControlEscapedUserIDSelectsTheFixture(t *testing.T) {
	instance := startServer(t, "")
	created := createControlFixture(t, instance, controlFixtureBody)
	escaped := "%" + fmt.Sprintf("%X", created.UserID[0]) + created.UserID[1:]

	status, _, body := request(
		t, instance, http.MethodDelete, fixturesPath+"/"+url.PathEscape("%")+escaped[1:], "", adminHeaders,
	)
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	require.Len(t, listControlFixtures(t, instance), 2)

	status, _, body = request(t, instance, http.MethodDelete, fixturesPath+"/"+escaped, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Len(t, listControlFixtures(t, instance), 1)
}

func TestFixtureControlRequiresAdminToken(t *testing.T) {
	instance := startServer(t, "")
	created := createControlFixture(t, instance, controlFixtureBody)
	baseline := listControlFixtures(t, instance)
	provider := authenticate(t, instance)
	requests := map[string]struct{ method, path, body string }{
		"list":   {http.MethodGet, fixturesPath, ""},
		"create": {http.MethodPost, fixturesPath, fixtureBody("other-reader", "other", "other-project")},
		"remove": {http.MethodDelete, fixturesPath + "/" + created.UserID, ""},
	}
	credentials := map[string][]string{
		"missing":       nil,
		"wrong":         {"wrong-admin-token"},
		"project token": {provider.Token()},
		"repeated":      {adminToken, adminToken},
	}
	for requestName, sent := range requests {
		for credentialName, values := range credentials {
			t.Run(requestName+" "+credentialName, func(t *testing.T) {
				req, err := http.NewRequestWithContext(
					t.Context(), sent.method, instance.URL+sent.path, strings.NewReader(sent.body),
				)
				require.NoError(t, err)
				for _, value := range values {
					req.Header.Add("X-SandStack-Admin-Token", value)
				}

				response, err := instance.Client().Do(req)

				require.NoError(t, err)
				require.NoError(t, response.Body.Close())
				assert.Equal(t, http.StatusUnauthorized, response.StatusCode)
				assert.Equal(t, baseline, listControlFixtures(t, instance))
			})
		}
	}
}

func TestFixtureControlRejectsInvalidRequests(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	createControlFixture(t, instance, controlFixtureBody)
	baseline := listControlFixtures(t, instance)
	tests := map[string]struct {
		body    string
		status  int
		message string
	}{
		"empty body":      {"", http.StatusBadRequest, invalidFixtureError},
		"malformed JSON":  {`{"fixture":`, http.StatusBadRequest, invalidFixtureError},
		"missing wrapper": {`{"username":"u","password":"p","project_name":"p"}`, http.StatusBadRequest, invalidFixtureError},
		"missing password": {
			`{"fixture":{"username":"u","project_name":"p"}}`, http.StatusBadRequest, invalidFixtureError,
		},
		"unknown field": {
			`{"fixture":{"username":"u","password":"p","project_name":"p","role":"admin"}}`,
			http.StatusBadRequest, invalidFixtureError,
		},
		"trailing data": {fixtureBody("u", "p", "p") + `{}`, http.StatusBadRequest, invalidFixtureError},
		"null username": {
			`{"fixture":{"username":null,"password":"p","project_name":"p"}}`, http.StatusBadRequest,
			invalidFixtureError,
		},
		"blank username": {
			fixtureBody(" ", "p", "p"), http.StatusBadRequest,
			"Fixture username, password, and project name are required\n",
		},
		"empty password": {
			fixtureBody("u", "", "p"), http.StatusBadRequest,
			"Fixture username, password, and project name are required\n",
		},
		"blank project": {
			fixtureBody("u", "p", "  "), http.StatusBadRequest,
			"Fixture username, password, and project name are required\n",
		},
		"admin token password": {
			fixtureBody("u", adminToken, "p"), http.StatusBadRequest,
			"Fixture password must differ from the SandStack admin token\n",
		},
		"primary username": {
			fixtureBody(username, "p", "p"), http.StatusConflict, "Fixture username already exists\n",
		},
		"configured username": {
			fixtureBody(secondUsername, "p", "p"), http.StatusConflict, "Fixture username already exists\n",
		},
		"created username": {
			fixtureBody(controlUsername, "p", "p"), http.StatusConflict, "Fixture username already exists\n",
		},
		"primary project": {
			fixtureBody("u", "p", projectName), http.StatusConflict, "Fixture project name already exists\n",
		},
		"configured project": {
			fixtureBody("u", "p", secondProjectName), http.StatusConflict, "Fixture project name already exists\n",
		},
		"created project": {
			fixtureBody("u", "p", controlProjectName), http.StatusConflict, "Fixture project name already exists\n",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, fixturesPath, test.body, adminHeaders)

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.message, string(body))
			assert.Equal(t, baseline, listControlFixtures(t, instance))
		})
	}
}

func TestFixtureControlRefusesToRemoveConfiguredFixtures(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	baseline := listControlFixtures(t, instance)
	require.Len(t, baseline, 2)
	second := authenticateSecond(t, instance)
	secondClient := identityClient(t, second, instance.URL)

	for _, fixture := range baseline {
		status, _, body := request(t, instance, http.MethodDelete, fixturesPath+"/"+fixture.UserID, "", adminHeaders)

		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "Configured fixtures cannot be removed\n", string(body))
	}
	status, _, body := request(
		t, instance, http.MethodDelete, fixturesPath+"/"+baseline[1].ProjectID, "", adminHeaders,
	)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.Equal(t, baseline, listControlFixtures(t, instance))
	checkClientCatalog(t, secondClient, instance.URL)
}

func TestGophercloudUsesControlFixtureUntilRemoved(t *testing.T) {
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
	assert.Equal(t, controlProjectName, available[0].Name)
	assert.Equal(t, "default", available[0].DomainID)
	serviceCatalog, err := result.ExtractServiceCatalog()
	require.NoError(t, err)
	assertGophercloudCatalogProject(t, serviceCatalog.Entries, instance.URL, created.ProjectID)

	volumeClient, err := openstack.NewBlockStorageV3(provider, endpoints)
	require.NoError(t, err)
	assert.Equal(t, instance.URL+volumePath+"/"+created.ProjectID+"/", volumeClient.Endpoint)
	volume, err := volumes.Create(
		t.Context(), volumeClient, volumes.CreateOpts{Name: "control-volume", Size: 1}, nil,
	).Extract()
	require.NoError(t, err)
	read, err := volumes.Get(t.Context(), volumeClient, volume.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "control-volume", read.Name)
	primaryVolumes, err := openstack.NewBlockStorageV3(authenticate(t, instance), endpoints)
	require.NoError(t, err)
	_, err = volumes.Get(t.Context(), primaryVolumes, volume.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	status, _, body := request(t, instance, http.MethodDelete, fixturesPath+"/"+created.UserID, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = volumes.Get(t.Context(), volumeClient, volume.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	assertClientUnauthorized(t, identity)
	_, err = openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	_, err = volumes.Get(t.Context(), primaryVolumes, volume.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func TestControlFixtureNamesGetNewIDsAfterRemoval(t *testing.T) {
	instance := startServer(t, "")
	first := createControlFixture(t, instance, controlFixtureBody)
	status, _, body := request(t, instance, http.MethodDelete, fixturesPath+"/"+first.UserID, "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	next := createControlFixture(t, instance, controlFixtureBody)

	assert.NotEqual(t, first.UserID, next.UserID)
	assert.NotEqual(t, first.ProjectID, next.ProjectID)
	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	checkClientCatalog(t, identityClient(t, provider, instance.URL), instance.URL)
}

func TestResetRemovesControlFixtures(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	configured := listControlFixtures(t, instance)
	createControlFixture(t, instance, controlFixtureBody)
	provider, err := openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	require.NoError(t, err)
	identity := identityClient(t, provider, instance.URL)
	checkClientCatalog(t, identity, instance.URL)

	status, _, body := request(t, instance, http.MethodPost, resetControlPath, "", adminHeaders)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, configured, listControlFixtures(t, instance))
	assertClientUnauthorized(t, identity)
	_, err = openstack.AuthenticatedClient(t.Context(), controlAuthOptions(instance))
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	checkClientCatalog(t, identityClient(t, authenticateSecond(t, instance), instance.URL), instance.URL)
}
