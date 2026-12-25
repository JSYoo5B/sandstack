package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	wireDomainID     = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
	domainUserPasswd = "domain-user-password"
	booleanEnum      = "[True, 'True', 'TRUE', 'true', False, 'False', 'FALSE', 'false', '', '1', '0', " +
		"'y', 'Y', 'n', 'N', 'on', 'ON', 'off', 'OFF', 'yes', 'no']"
)

func domainAdminClient(t *testing.T, instance *httptest.Server, system bool) *gophercloud.ServiceClient {
	t.Helper()
	body := ""
	if system {
		body = `{"scope":"system"}`
	}
	provider, err := openstack.NewClient(instance.URL + identityPath)
	require.NoError(t, err)
	provider.SetToken(issueAdminToken(t, instance, body).ID)
	return &gophercloud.ServiceClient{ProviderClient: provider, Endpoint: instance.URL + identityPath + "/"}
}

func createWireDomain(t *testing.T, instance *httptest.Server, admin, body string) map[string]any {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/domains", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Domain map[string]any `json:"domain"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Domain
}

func domainUserToken(t *testing.T, instance *httptest.Server, admin, domainID string) string {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		fmt.Sprintf(`{"project":{"name":"domain-project","domain_id":%q}}`, domainID))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var project struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &project))
	status, data = keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		fmt.Sprintf(`{"user":{"name":"domain-user","domain_id":%q,"password":%q}}`, domainID, domainUserPasswd))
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
	token, issued := issueToken(t, instance, domainUserAuth(domainID, project.Project.ID))
	require.NotEmpty(t, token, "%s", issued)
	return token
}

func domainUserAuth(domainID, projectID string) string {
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{`+
		`"name":"domain-user","domain":{"id":%q},"password":%q}}},"scope":{"project":{"id":%q}}}}`,
		domainID, domainUserPasswd, projectID)
}

func TestGophercloudManagesDomains(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, true), t.Context()
	disabled := false

	created, err := domains.Create(ctx, client, domains.CreateOpts{
		Name: "gophercloud-domain", Description: "created",
	}).Extract()
	require.NoError(t, err)
	read, err := domains.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := domains.List(client, domains.ListOpts{Name: "gophercloud-domain"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := domains.ExtractDomains(pages)
	require.NoError(t, err)
	description := "updated"
	updated, err := domains.Update(ctx, client, created.ID, domains.UpdateOpts{
		Description: &description, Enabled: &disabled,
	}).Extract()
	require.NoError(t, err)
	pages, err = domains.List(client, domains.ListOpts{Enabled: &disabled}).AllPages(ctx)
	require.NoError(t, err)
	disabledDomains, err := domains.ExtractDomains(pages)
	require.NoError(t, err)
	deleteErr := domains.Delete(ctx, client, created.ID).ExtractErr()
	_, missingErr := domains.Get(ctx, client, created.ID).Extract()

	assert.Regexp(t, keystoneID, created.ID)
	assert.Equal(t, "gophercloud-domain", created.Name)
	assert.Equal(t, "created", created.Description)
	assert.True(t, created.Enabled)
	assert.Equal(t, *created, *read)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	assert.Equal(t, "updated", updated.Description)
	assert.False(t, updated.Enabled)
	require.Len(t, disabledDomains, 1)
	assert.Equal(t, created.ID, disabledDomains[0].ID)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

func TestGophercloudRefusesDeletingEnabledDomains(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, false), t.Context()
	created, err := domains.Create(ctx, client, domains.CreateOpts{Name: "enabled-domain"}).Extract()
	require.NoError(t, err)

	err = domains.Delete(ctx, client, created.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = domains.Get(ctx, client, created.ID).Extract()
	assert.NoError(t, err)
}

func TestDomainCreateAndUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	self := instance.URL + identityPath + "/domains/" + wireDomainID

	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/domains",
		`{"domain":{"name":" wire ","explicit_domain_id":"`+wireDomainID+`","tags":["a"],"extra-key":1}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	assert.JSONEq(t, `{"domain":{"id":"`+wireDomainID+`","name":"wire","description":"","enabled":true,`+
		`"tags":["a"],"options":{},"extra_key":1,"links":{"self":"`+self+`"}}}`, string(data))

	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"description":null,"enabled":false,"options":{"immutable":true}}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"domain":{"id":"`+wireDomainID+`","name":"wire","description":null,"enabled":false,`+
		`"tags":["a"],"options":{"immutable":true},"extra_key":1,"links":{"self":"`+self+`"}}}`, string(data))

	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/domains?enabled=0", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"domains":[{"id":"`+wireDomainID+`","name":"wire","description":null,"enabled":false,`+
		`"tags":["a"],"options":{"immutable":true},"extra_key":1,"links":{"self":"`+self+`"}}],`+
		`"links":{"self":"`+instance.URL+identityPath+`/domains?enabled=0","previous":null,"next":null}}`,
		string(data))

	status, headers, body := request(t, instance, http.MethodHead, identityPath+"/domains", "",
		map[string]string{"X-Auth-Token": admin})
	assert.Equal(t, http.StatusOK, status)
	requireJSON(t, headers)
	assert.Empty(t, body)
}

func TestDomainRequestErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	locked := createWireDomain(t, instance, admin, `{"domain":{"name":"locked","options":{"immutable":true}}}`)
	lockedID := locked["id"].(string)

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		message                  string
	}{
		{"missing domain", http.MethodPost, "/domains", `{}`, http.StatusBadRequest,
			"'domain' is a required property"},
		{"empty name", http.MethodPost, "/domains", `{"domain":{"name":""}}`, http.StatusBadRequest,
			"Invalid input for field/attribute name. Value: . '' should be non-empty"},
		{"unexpected property", http.MethodPost, "/domains", `{"domain":{"name":"x"},"other":1}`,
			http.StatusBadRequest, "Additional properties are not allowed ('other' was unexpected)"},
		{"explicit ID format", http.MethodPost, "/domains", `{"domain":{"name":"x","explicit_domain_id":"abc"}}`,
			http.StatusBadRequest, "Domain ID does not conform to required UUID format."},
		{"duplicate name", http.MethodPost, "/domains", `{"domain":{"name":"Default"}}`, http.StatusConflict,
			"Conflict occurred attempting to store project - it is not permitted to have two projects acting as " +
				"domains with the same name: Default."},
		{"federated name", http.MethodPost, "/domains", `{"domain":{"name":"Federated"}}`,
			http.StatusInternalServerError,
			"An unexpected error prevented the server from fulfilling your request."},
		{"empty update", http.MethodPatch, "/domains/default", `{"domain":{}}`, http.StatusBadRequest,
			"Invalid input for field/attribute domain. Value: {}. {} should be non-empty"},
		{"unknown update", http.MethodPatch, "/domains/missing", `{"domain":{"name":"x"}}`, http.StatusNotFound,
			"Could not find domain: missing."},
		{"immutable update", http.MethodPatch, "/domains/" + lockedID, `{"domain":{"name":"x"}}`,
			http.StatusForbidden, "Unable to update immutable domain resource: `" + lockedID +
				". Set resource option \"immutable\" to false first."},
		{"enabled delete", http.MethodDelete, "/domains/default", "", http.StatusForbidden,
			"Cannot delete a domain that is enabled, please disable it first."},
		{"enabled delete as project", http.MethodDelete, "/projects/default", "", http.StatusBadRequest,
			"cannot delete an enabled project acting as a domain. Please disable the project default first."},
		{"unknown delete", http.MethodDelete, "/domains/missing", "", http.StatusNotFound,
			"Could not find domain: missing."},
		{"enabled filter", http.MethodGet, "/domains?enabled=f", "", http.StatusBadRequest,
			"Invalid input for field/attribute enabled. Value: f. 'f' is not one of " + booleanEnum},
		{"empty name filter", http.MethodGet, "/domains?name=", "", http.StatusBadRequest,
			"Invalid input for field/attribute name. Value: . '' should be non-empty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, test.method, test.path, test.body)

			encoded, err := json.Marshal(test.message)
			require.NoError(t, err)
			assert.Equal(t, test.status, status, "%s", data)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%s}}`,
				test.status, http.StatusText(test.status), encoded), string(data))
		})
	}
}

func TestDomainRoutesRefuseMembersAndAnonymousCallers(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()

	for _, test := range []struct{ method, path, body, action string }{
		{http.MethodGet, "/domains", "", "identity:list_domains"},
		{http.MethodPost, "/domains", `{"domain":{"name":"x"}}`, "identity:create_domain"},
		{http.MethodPatch, "/domains/default", `{"domain":{"name":"x"}}`, "identity:update_domain"},
		{http.MethodDelete, "/domains/default", "", "identity:delete_domain"},
	} {
		t.Run(test.method, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, member, test.method, test.path, test.body)
			anonymous, _, anonymousData := request(t, instance, test.method, identityPath+test.path, test.body, nil)
			invalid, invalidData := keystoneRequest(t, instance, "invalid", test.method, test.path, `{}`)

			assert.Equal(t, http.StatusForbidden, status, "%s", data)
			assert.JSONEq(t, forbiddenBody(test.action), string(data))
			assert.Equal(t, http.StatusUnauthorized, anonymous, "%s", anonymousData)
			assert.Equal(t, http.StatusUnauthorized, invalid, "%s", invalidData)
		})
	}
}

func TestDisablingADomainRevokesItsTokensAndDeletingRemovesItsUsers(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createWireDomain(t, instance, admin, `{"domain":{"name":"tenant","explicit_domain_id":"`+wireDomainID+`"}}`)
	token := domainUserToken(t, instance, admin, wireDomainID)
	check := func() int {
		status, _ := keystoneRequest(t, instance, token, http.MethodGet, "/auth/projects", "")
		return status
	}
	require.Equal(t, http.StatusOK, check())

	status, data := keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	disabled := check()
	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"enabled":true}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	reenabled := check()
	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	deleted, data := keystoneRequest(t, instance, admin, http.MethodDelete, "/domains/"+wireDomainID, "")
	authStatus, _, _ := request(t, instance, http.MethodPost, tokensPath, domainUserAuth(wireDomainID, "unused"), nil)
	recreated, _ := keystoneRequest(t, instance, admin, http.MethodPost, "/domains",
		`{"domain":{"name":"tenant","explicit_domain_id":"`+wireDomainID+`"}}`)

	assert.Equal(t, http.StatusNotFound, disabled)
	assert.Equal(t, http.StatusOK, reenabled)
	assert.Equal(t, http.StatusNoContent, deleted, "%s", data)
	assert.Equal(t, http.StatusNotFound, check())
	assert.Equal(t, http.StatusUnauthorized, authStatus)
	assert.Equal(t, http.StatusCreated, recreated)
}
