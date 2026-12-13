package conformance

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminSessionsAreLabeledAndNormalized(t *testing.T) {
	opened := openTarget(t, TargetConfig{Side: SideSubject})
	env := newEnv(t, "admin", opened)
	env.recorder.Start()

	admin := env.Admin()
	_, adminErr := projects.Get(env.Ctx(), admin.Identity(), admin.ProjectID()).Extract()
	system := env.AdminSystem()
	_, systemErr := projects.Get(env.Ctx(), system.Identity(), admin.ProjectID()).Extract()
	primary := env.Primary()
	_, primaryErr := projects.Get(env.Ctx(), primary.Identity(), primary.ProjectID()).Extract()
	env.recorder.Stop()
	transcript := env.transcript()

	require.NoError(t, adminErr)
	require.NoError(t, systemErr)
	require.NoError(t, primaryErr)
	assert.NotEmpty(t, admin.ProjectID())
	assert.Empty(t, system.ProjectID())
	assert.Equal(t, admin.UserID(), system.UserID())
	require.Len(t, transcript.Exchanges, 3)
	identities := []string{}
	paths := []string{}
	for _, exchange := range transcript.Exchanges {
		identities = append(identities, exchange.Identity)
		paths = append(paths, exchange.Path)
	}
	assert.Equal(t, []string{"admin", "admin-system", "primary"}, identities)
	assert.Equal(t, []string{
		"/projects/{admin-project}",
		"/projects/{admin-project}",
		"/projects/{primary-project}",
	}, paths)
	project := transcript.Exchanges[0].ResponseBody.(map[string]any)["project"].(map[string]any)
	assert.Equal(t, "{admin-project}", project["id"])
	assert.Equal(t, "admin", project["name"])
}

func TestReaderHoldsOnlyTheReaderRoleInARunProject(t *testing.T) {
	opened := openTarget(t, TargetConfig{Side: SideSubject})
	var userID, projectID string
	var adminIdentity *gophercloud.ServiceClient

	t.Run("reader", func(t *testing.T) {
		env := newEnv(t, "reader", opened)
		env.recorder.Start()
		reader := env.Reader()
		identity := reader.Identity()
		inspected := tokens.Get(env.Ctx(), identity, identity.Token())
		env.recorder.Stop()
		transcript := env.transcript()
		userID, projectID = reader.UserID(), reader.ProjectID()
		adminIdentity = env.Admin().Identity()

		roles, rolesErr := inspected.ExtractRoles()
		require.NoError(t, rolesErr)
		project, projectErr := inspected.ExtractProject()
		require.NoError(t, projectErr)
		assert.Same(t, reader, env.Reader())
		assert.Equal(t, []string{"reader"}, tokenRoleNames(roles))
		assert.Equal(t, env.Name("reader"), project.Name)
		require.Len(t, transcript.Exchanges, 1)
		assert.Equal(t, "reader", transcript.Exchanges[0].Identity)
		token := transcript.Exchanges[0].ResponseBody.(map[string]any)["token"].(map[string]any)
		assert.Equal(t, "{reader-project}", token["project"].(map[string]any)["id"])
		assert.Equal(t, "{reader-user}", token["user"].(map[string]any)["id"])
	})

	_, userErr := users.Get(t.Context(), adminIdentity, userID).Extract()
	_, projectErr := projects.Get(t.Context(), adminIdentity, projectID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(userErr, http.StatusNotFound), "%v", userErr)
	assert.True(t, gophercloud.ResponseCodeIs(projectErr, http.StatusNotFound), "%v", projectErr)
}

func TestAdminSkipsWithoutAdministrator(t *testing.T) {
	opened := openTarget(t, TargetConfig{Side: SideSubject})
	withoutControl := *opened
	withoutControl.control = nil
	skipped := false

	t.Run("admin", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		env := newEnv(t, "admin", &withoutControl)

		env.Admin()
	})

	assert.True(t, skipped)
}

func TestAdminCloudConfigurationFromEnvironment(t *testing.T) {
	values := map[string]string{
		"SANDSTACK_CONFORMANCE_REFERENCE_CLOUD":              "devstack",
		"SANDSTACK_CONFORMANCE_REFERENCE_ALT_CLOUD":          "devstack-alt",
		"SANDSTACK_CONFORMANCE_REFERENCE_ADMIN_CLOUD":        "devstack-admin",
		"SANDSTACK_CONFORMANCE_REFERENCE_ADMIN_SYSTEM_CLOUD": "devstack-system-admin",
		"SANDSTACK_CONFORMANCE_SUBJECT_ADMIN_CLOUD":          "devstack-admin",
	}
	lookup := func(name string) string { return values[name] }

	reference, referenceErr := LoadTargetConfig(SideReference, lookup)
	_, subjectErr := LoadTargetConfig(SideSubject, lookup)

	require.NoError(t, referenceErr)
	assert.Equal(t, "devstack-admin", reference.AdminCloud)
	assert.Equal(t, "devstack-system-admin", reference.AdminSystemCloud)
	assert.ErrorContains(t, subjectErr, "SANDSTACK_CONFORMANCE_SUBJECT_CLOUD is required")
}

func TestAdminCredentialsFromClouds(t *testing.T) {
	cloudsFile := filepath.Join(t.TempDir(), "clouds.yaml")
	require.NoError(t, os.WriteFile(cloudsFile, []byte(`clouds:
  admin:
    auth:
      auth_url: http://192.0.2.10/identity/v3
      username: admin
      password: admin-password
      project_name: admin
      user_domain_id: default
      project_domain_id: default
  admin-system:
    auth:
      auth_url: http://192.0.2.10/identity/v3
      username: admin
      password: admin-password
      system_scope: all
      user_domain_id: default
`), 0o600))
	t.Setenv("OS_CLIENT_CONFIG_FILE", cloudsFile)
	rescoped := &target{config: TargetConfig{Side: SideReference, Cloud: "demo", AdminCloud: "admin"}}
	dedicated := &target{config: TargetConfig{
		Side: SideReference, Cloud: "demo", AdminCloud: "admin", AdminSystemCloud: "admin-system",
	}}
	missing := &target{config: TargetConfig{Side: SideReference, Cloud: "demo", AltCloud: "alt"}}

	project, projectOK, projectErr := rescoped.adminCredentials(t.Context(), adminProjectScope)
	system, systemOK, systemErr := rescoped.adminCredentials(t.Context(), adminSystemScope)
	named, namedOK, namedErr := dedicated.adminCredentials(t.Context(), adminSystemScope)
	_, missingOK, missingErr := missing.adminCredentials(t.Context(), adminProjectScope)

	require.NoError(t, projectErr)
	require.NoError(t, systemErr)
	require.NoError(t, namedErr)
	require.NoError(t, missingErr)
	assert.True(t, projectOK)
	assert.Equal(t, "admin", project.Auth.Scope.ProjectName)
	assert.True(t, systemOK)
	assert.Equal(t, &gophercloud.AuthScope{System: true}, system.Auth.Scope)
	assert.Empty(t, system.Auth.TenantName)
	assert.True(t, namedOK)
	assert.True(t, named.Auth.Scope.System)
	assert.False(t, missingOK)
}

func TestDomainRemovalDisablesBeforeDelete(t *testing.T) {
	keystone := newFakeDomains()
	server := httptest.NewServer(keystone)
	t.Cleanup(server.Close)
	client := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{}, Endpoint: server.URL + "/v3/"}

	created, createErr := createDomain(t.Context(), client, "sscf-cf00000000-isolation")
	require.NoError(t, createErr)
	removeErr := removeDomain(t.Context(), client, created.ID)

	require.NoError(t, removeErr)
	assert.Equal(t, "sscf-cf00000000-isolation", created.Name)
	assert.Equal(t, []string{
		"POST /v3/domains",
		"PATCH /v3/domains/" + created.ID + ` {"domain":{"enabled":false}}`,
		"DELETE /v3/domains/" + created.ID,
	}, keystone.requests)
}

func TestDomainRemovalKeepsEnabledDomain(t *testing.T) {
	keystone := newFakeDomains()
	server := httptest.NewServer(keystone)
	t.Cleanup(server.Close)
	client := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{}, Endpoint: server.URL + "/v3/"}

	removeErr := removeDomain(t.Context(), client, "absent")

	assert.True(t, gophercloud.ResponseCodeIs(removeErr, http.StatusNotFound))
	assert.Equal(t, []string{`PATCH /v3/domains/absent {"domain":{"enabled":false}}`}, keystone.requests)
}

type fakeDomains struct {
	domains  map[string]map[string]any
	requests []string
}

func newFakeDomains() *fakeDomains {
	return &fakeDomains{domains: map[string]map[string]any{}}
}

func (f *fakeDomains) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	request := r.Method + " " + r.URL.Path
	if r.Method == http.MethodPatch {
		request += " " + string(body)
	}
	f.requests = append(f.requests, request)
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodPost && r.URL.Path == "/v3/domains" {
		var create struct {
			Domain map[string]any `json:"domain"`
		}
		_ = json.Unmarshal(body, &create)
		create.Domain["id"] = "0123456789abcdef0123456789abcdef"
		create.Domain["enabled"] = true
		f.domains[create.Domain["id"].(string)] = create.Domain
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"domain": create.Domain})
		return
	}
	id := filepath.Base(r.URL.Path)
	domain, ok := f.domains[id]
	switch {
	case !ok:
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodPatch:
		domain["enabled"] = false
		_ = json.NewEncoder(w).Encode(map[string]any{"domain": domain})
	case r.Method == http.MethodDelete && domain["enabled"] == false:
		delete(f.domains, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusForbidden)
	}
}
