package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L392-L401
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py#L105-L118
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L87-L99
func TestGophercloudDiscoversIdentityResourcesWithEscapedIDs(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	for name, provider := range map[string]*gophercloud.ProviderClient{
		"primary": authenticate(t, instance), "second": authenticateSecond(t, instance),
	} {
		t.Run(name, func(t *testing.T) {
			client, ctx := identityClient(t, provider, instance.URL), t.Context()
			userID, projectID := tokenUserID(t, provider), tokenProjectID(t, provider)
			t.Run("user projects", func(t *testing.T) {
				pages, err := users.ListProjects(client, userID).AllPages(ctx)
				require.NoError(t, err)
				baseline, err := projects.ExtractProjects(pages)
				require.NoError(t, err)
				require.Len(t, baseline, 1)
				escaped := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])

				pages, err = users.ListProjects(client, escaped).AllPages(ctx)

				require.NoError(t, err)
				read, err := projects.ExtractProjects(pages)
				require.NoError(t, err)
				require.Len(t, read, 1)
				assert.Equal(t, baseline, read)
				assert.Equal(t, projectID, read[0].ID)
			})
			t.Run("project", func(t *testing.T) {
				baseline, err := projects.Get(ctx, client, projectID).Extract()
				require.NoError(t, err)
				escaped := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])

				read, err := projects.Get(ctx, client, escaped).Extract()

				require.NoError(t, err)
				assert.Equal(t, baseline, read)
				assert.Equal(t, projectID, read.ID)
			})
			t.Run("domain", func(t *testing.T) {
				baseline, err := domains.Get(ctx, client, "default").Extract()
				require.NoError(t, err)

				read, err := domains.Get(ctx, client, "%64efault").Extract()

				require.NoError(t, err)
				assert.Equal(t, baseline, read)
				assert.Equal(t, "default", read.ID)
			})
		})
	}
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L152-L168
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py#L36-L47
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L36-L47
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/project.py#L161-L185
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/domain.py#L65-L74
func TestKeystoneDiscoveryRoutesDecodeIDsOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	userID, projectID := tokenUserID(t, provider), tokenProjectID(t, provider)
	escape := func(id string) string { return fmt.Sprintf("%%%02X%s", id[0], id[1:]) }
	projectPath := identityPath + "/projects/" + projectID
	project := fmt.Sprintf(`{"id":%q,"name":%q,"domain_id":"default","description":"",`+
		`"enabled":true,"parent_id":"default","is_domain":false,"tags":[],"options":{},"links":{"self":%q}}`,
		projectID, projectName, instance.URL+projectPath)
	for _, resource := range []struct {
		name, canonical, encoded, foreign, unknown, doubled, action, expected string
	}{
		{
			name: "user projects", canonical: identityPath + "/users/" + userID + "/projects",
			encoded: identityPath + "/users/" + escape(userID) + "/projects",
			foreign: identityPath + "/users/" + escape(tokenUserID(t, second)) + "/projects",
			unknown: identityPath + "/users/unknown%2Duser/projects",
			doubled: identityPath + "/users/%25" + escape(userID)[1:] + "/projects",
			action:  "identity:list_user_projects",
			expected: fmt.Sprintf(`{"projects":[%s],"links":{"self":%q,"previous":null,"next":null}}`,
				project, instance.URL+identityPath+"/users/"+userID+"/projects"),
		},
		{
			name: "project", canonical: projectPath,
			encoded: identityPath + "/projects/" + escape(projectID),
			foreign: identityPath + "/projects/" + escape(tokenProjectID(t, second)),
			unknown: identityPath + "/projects/unknown%2Dproject",
			doubled: identityPath + "/projects/%25" + escape(projectID)[1:],
			action:  "identity:get_project", expected: `{"project":` + project + `}`,
		},
		{
			name: "domain", canonical: identityPath + "/domains/default", encoded: identityPath + "/domains/%64efault",
			foreign: identityPath + "/domains/other%2Ddomain", unknown: identityPath + "/domains/unknown%2Ddomain",
			doubled: identityPath + "/domains/%2564efault", action: "identity:get_domain",
			expected: fmt.Sprintf(`{"domain":{"id":"default","name":"Default","description":"The default domain",`+
				`"enabled":true,"tags":[],"options":{},"links":{"self":%q}}}`, instance.URL+identityPath+"/domains/default"),
		},
	} {
		t.Run(resource.name, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				t.Run(method, func(t *testing.T) {
					for _, token := range []string{"", "invalid-token"} {
						status, headers, body := request(t, instance, method, resource.encoded, "",
							map[string]string{"X-Auth-Token": token})
						require.Equal(t, http.StatusUnauthorized, status, "%s", body)
						assert.Equal(t, `Keystone uri="`+instance.URL+identityPath+`"`, headers.Get("WWW-Authenticate"))
						if method == http.MethodHead {
							assert.Empty(t, body)
						}
					}
					for _, path := range []string{resource.foreign, resource.unknown, resource.doubled} {
						status, headers, body := request(t, instance, method, path, "",
							map[string]string{"X-Auth-Token": provider.Token()})
						require.Equal(t, http.StatusForbidden, status, "%s", body)
						requireJSON(t, headers)
						if method == http.MethodHead {
							assert.Empty(t, body)
						} else {
							assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":403,"title":"Forbidden","message":%q}}`,
								"You are not authorized to perform the requested action: "+resource.action+"."), string(body))
						}
					}
					auth := map[string]string{"X-Auth-Token": provider.Token()}
					status, _, baseline := request(t, instance, method, resource.canonical, "", auth)
					require.Equal(t, http.StatusOK, status, "%s", baseline)

					status, headers, body := request(t, instance, method, resource.encoded, "", auth)

					require.Equal(t, http.StatusOK, status, "%s", body)
					requireJSON(t, headers)
					assert.Equal(t, "no-store", headers.Get("Cache-Control"))
					if method == http.MethodHead {
						assert.Empty(t, body)
					} else {
						assert.JSONEq(t, resource.expected, string(body))
						assert.JSONEq(t, string(baseline), string(body))
					}
					status, _, body = request(t, instance, method, resource.encoded, "",
						map[string]string{"X-Auth-Token": unscoped.Token()})
					if resource.name == "user projects" {
						require.Equal(t, http.StatusOK, status, "%s", body)
						if method == http.MethodGet {
							assert.JSONEq(t, resource.expected, string(body))
						}
					} else {
						require.Equal(t, http.StatusForbidden, status, "%s", body)
					}
				})
			}
			if resource.name == "user projects" {
				for _, filter := range []struct {
					query string
					count int
				}{
					{"name=" + url.QueryEscape(projectName) + "&domain_id=default&enabled=true", 1},
					{"name=" + url.QueryEscape(escape(projectName)), 0},
					{"domain_id=%2564efault", 0},
					{"enabled=false", 0},
				} {
					status, headers, body := request(t, instance, http.MethodGet, resource.encoded+"?"+filter.query, "",
						map[string]string{"X-Auth-Token": provider.Token()})
					require.Equal(t, http.StatusOK, status, "%s", body)
					requireJSON(t, headers)
					var listed struct {
						Projects []json.RawMessage `json:"projects"`
						Links    struct {
							Self string `json:"self"`
						} `json:"links"`
					}
					require.NoError(t, json.Unmarshal(body, &listed))
					assert.Len(t, listed.Projects, filter.count)
					assert.Equal(t, instance.URL+resource.canonical+"?"+filter.query, listed.Links.Self)
					if filter.count == 1 {
						require.Len(t, listed.Projects, 1)
						assert.JSONEq(t, project, string(listed.Projects[0]))
					}
				}
			}
		})
	}
}
