package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const authDomainsPath = identityPath + "/auth/domains"

func TestGophercloudReadsOwnProjectAndDomain(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryClient := identityClient(t, primary, instance.URL)
	secondClient := identityClient(t, second, instance.URL)
	primaryProjectID := tokenProjectID(t, primary)
	secondProjectID := tokenProjectID(t, second)
	clients := map[string]struct {
		client    *gophercloud.ServiceClient
		projectID string
		name      string
	}{
		"primary": {primaryClient, primaryProjectID, projectName},
		"second":  {secondClient, secondProjectID, secondProjectName},
	}
	for name, fixture := range clients {
		t.Run(name, func(t *testing.T) {
			project, projectErr := projects.Get(t.Context(), fixture.client, fixture.projectID).Extract()
			domainPages, domainsErr := domains.ListAvailable(fixture.client).AllPages(t.Context())
			domain, domainErr := domains.Get(t.Context(), fixture.client, "default").Extract()

			require.NoError(t, projectErr)
			assert.Equal(t, &projects.Project{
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
			}, project)
			require.NoError(t, domainsErr)
			available, err := domains.ExtractDomains(domainPages)
			require.NoError(t, err)
			assert.Empty(t, available)
			require.NoError(t, domainErr)
			assert.Equal(t, &domains.Domain{
				ID:          "default",
				Name:        "Default",
				Description: "The default domain",
				Enabled:     true,
				Links:       map[string]any{"self": instance.URL + identityPath + "/domains/default"},
			}, domain)
		})
	}

	_, primaryErr := projects.Get(t.Context(), primaryClient, secondProjectID).Extract()
	_, secondErr := projects.Get(t.Context(), secondClient, primaryProjectID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(primaryErr, http.StatusForbidden), "%v", primaryErr)
	assert.True(t, gophercloud.ResponseCodeIs(secondErr, http.StatusForbidden), "%v", secondErr)
}

// https://docs.openstack.org/api-ref/identity/v3/#show-project-details
// https://docs.openstack.org/api-ref/identity/v3/#get-available-domain-scopes
// https://docs.openstack.org/api-ref/identity/v3/#show-domain-details
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/projects.py#L36-L47
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/projects.py#L107-L118
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/project.py#L18-L29
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L153-L184
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/domains.py#L36-L47
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/domains.py#L89-L99
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/domain.py#L52-L57
func TestProjectAndDomainReadWire(t *testing.T) {
	const publicOrigin = "https://identity.example.test"
	instance := startServerWithSecondFixture(t, publicOrigin)
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryProjectID := tokenProjectID(t, primary)
	secondProjectID := tokenProjectID(t, second)
	auth := map[string]string{"X-Auth-Token": primary.Token()}
	projectPath := identityPath + "/projects/" + primaryProjectID
	domainPath := identityPath + "/domains/default"
	forbidden := func(action string) string {
		return fmt.Sprintf(`{"error":{
  "code":403,
  "title":"Forbidden",
  "message":"You are not authorized to perform the requested action: %s."
}}`, action)
	}

	readable := map[string]string{
		projectPath: fmt.Sprintf(`{"project":{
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
}}`, primaryProjectID, projectName, publicOrigin+projectPath),
		authDomainsPath: fmt.Sprintf(`{"domains":[],"links":{"self":%q,"previous":null,"next":null}}`,
			publicOrigin+authDomainsPath),
		domainPath: fmt.Sprintf(`{"domain":{
  "id":"default",
  "name":"Default",
  "description":"The default domain",
  "enabled":true,
  "tags":[],
  "options":{},
  "links":{"self":%q}
}}`, publicOrigin+domainPath),
	}
	for path, expected := range readable {
		t.Run(path, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
			headStatus, _, headBody := request(t, instance, http.MethodHead, path, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
			assert.Equal(t, http.StatusOK, headStatus)
			assert.Empty(t, headBody)
		})
	}

	refused := map[string]struct {
		path   string
		action string
	}{
		"another fixture's project": {identityPath + "/projects/" + secondProjectID, "identity:get_project"},
		"unknown project":           {identityPath + "/projects/00000000000000000000000000000000", "identity:get_project"},
		"unknown domain":            {identityPath + "/domains/00000000000000000000000000000000", "identity:get_domain"},
	}
	for name, test := range refused {
		t.Run(name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, test.path, "", auth)

			require.Equal(t, http.StatusForbidden, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, forbidden(test.action), string(body))
		})
	}

	unauthenticated := map[string]map[string]string{
		"missing token": nil,
		"invalid token": {"X-Auth-Token": "invalid"},
	}
	for name, headers := range unauthenticated {
		for _, path := range []string{projectPath, authDomainsPath, domainPath} {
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
}
