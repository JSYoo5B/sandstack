package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudAuthenticatesThroughIdentityVersionDiscovery(t *testing.T) {
	instance := startServer(t, "")
	baseline := authenticate(t, instance)
	baselineClient := identityClient(t, baseline, instance.URL)
	expectedProject, err := projects.Get(t.Context(), baselineClient, tokenProjectID(t, baseline)).Extract()
	require.NoError(t, err)
	expectedPages, err := catalog.List(baselineClient).AllPages(t.Context())
	require.NoError(t, err)
	expectedCatalog, err := catalog.ExtractServiceCatalog(expectedPages)
	require.NoError(t, err)
	for _, suffix := range []string{"/identity", "/identity/"} {
		t.Run(suffix, func(t *testing.T) {
			opts := authOptions(instance)
			opts.IdentityEndpoint = instance.URL + suffix
			provider, err := openstack.AuthenticatedClient(t.Context(), opts)
			require.NoError(t, err)
			client := identityClient(t, provider, instance.URL)
			project, err := projects.Get(t.Context(), client, tokenProjectID(t, provider)).Extract()
			require.NoError(t, err)
			assert.Equal(t, expectedProject, project)
			pages, err := catalog.List(client).AllPages(t.Context())
			require.NoError(t, err)
			actualCatalog, err := catalog.ExtractServiceCatalog(pages)
			require.NoError(t, err)
			assert.Equal(t, expectedCatalog, actualCatalog)
		})
	}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py#L28-L102
func TestIdentityVersionDiscoveryMetadataAndMethods(t *testing.T) {
	for _, publicURL := range []string{"", "https://identity.example.test"} {
		t.Run(publicURL, func(t *testing.T) {
			instance := startServer(t, publicURL)
			origin := publicURL
			if origin == "" {
				origin = instance.URL
			}
			version := map[string]any{
				"id": "v3.14", "status": "stable", "updated": "2020-04-07T00:00:00Z",
				"links": []any{map[string]any{"rel": "self", "href": origin + "/identity/v3/"}},
				"media-types": []any{map[string]any{
					"base": "application/json", "type": "application/vnd.openstack.identity-v3+json",
				}},
			}
			for _, path := range []string{"/identity", "/identity/", identityPath, identityPath + "/"} {
				t.Run(path, func(t *testing.T) {
					root := path == "/identity" || path == "/identity/"
					expected := map[string]any{"version": version}
					expectedStatus := http.StatusOK
					if root {
						expectedStatus = http.StatusMultipleChoices
						expected = map[string]any{"versions": map[string]any{"values": []any{version}}}
					}
					encoded, err := json.Marshal(expected)
					require.NoError(t, err)
					for _, method := range []string{http.MethodGet, http.MethodHead} {
						status, headers, body := request(t, instance, method, path+"?ignored=value", "",
							map[string]string{"X-Auth-Token": "invalid-token"})
						require.Equal(t, expectedStatus, status, "%s", body)
						requireJSON(t, headers)
						assert.Empty(t, headers.Get("X-Subject-Token"))
						if root {
							assert.Equal(t, origin+"/identity/v3/", headers.Get("Location"))
						}
						if method == http.MethodHead {
							assert.Empty(t, body)
						} else {
							assert.JSONEq(t, string(encoded), string(body))
						}
					}
					status, headers, body := request(t, instance, http.MethodOptions, path, "", nil)
					require.Equal(t, http.StatusOK, status, "%s", body)
					assert.Empty(t, body)
					assert.Contains(t, headers.Get("Content-Type"), "text/html")
					assert.ElementsMatch(t, []string{"GET", "HEAD", "OPTIONS"}, splitDiscoveryAllow(headers))
					for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
						status, headers, body := request(t, instance, method, path, "", nil)
						require.Equal(t, http.StatusMethodNotAllowed, status, "%s", body)
						assert.Contains(t, headers.Get("Content-Type"), "text/html")
						assert.ElementsMatch(t, []string{"GET", "HEAD", "OPTIONS"}, splitDiscoveryAllow(headers))
					}
				})
			}
		})
	}
}

func splitDiscoveryAllow(headers http.Header) []string {
	values := strings.Split(headers.Get("Allow"), ",")
	for index := range values {
		values[index] = strings.TrimSpace(values[index])
	}
	return values
}

func TestIdentityDiscoveryRetainsGlobalJSONBodyPrecheck(t *testing.T) {
	instance := startServer(t, "")
	for _, path := range []string{"/identity", "/identity/", identityPath, identityPath + "/", "/identity/v30/users"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete, http.MethodOptions} {
			status, headers, body := request(t, instance, method, path, "{",
				map[string]string{"X-Auth-Token": "invalid-token", "Content-Type": "application/json"})
			if method == http.MethodOptions {
				assert.Equal(t, http.StatusOK, status, path)
				assert.Empty(t, body, path)
				continue
			}
			require.Equal(t, http.StatusBadRequest, status, "%s %s: %s", method, path, body)
			requireJSON(t, headers)
			if method == http.MethodHead {
				assert.Empty(t, body)
			} else {
				assertEC2ExchangeError(t, status, body, http.StatusBadRequest, identityInvalidJSONMessage)
			}
		}
	}
	status, _, body := request(t, instance, http.MethodPost, "/identity-extra/v3/users", "{", nil)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py#L55-L102
func TestIdentityVersionDiscoveryJSONHome(t *testing.T) {
	instance := startServer(t, "")
	for _, test := range []struct {
		path   string
		prefix string
	}{
		{"/identity", "/v3"},
		{"/identity/", "/v3"},
		{"/identity/v3", ""},
		{"/identity/v3/", ""},
	} {
		t.Run(test.path, func(t *testing.T) {
			headers := map[string]string{"Accept": "application/json-home"}

			status, responseHeaders, body := request(t, instance, http.MethodGet, test.path, "", headers)
			headStatus, headHeaders, headBody := request(t, instance, http.MethodHead, test.path, "", headers)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, "application/json-home", responseHeaders.Get("Content-Type"))
			assert.Empty(t, responseHeaders.Get("Location"))
			var document struct {
				Resources map[string]map[string]any `json:"resources"`
			}
			require.NoError(t, json.Unmarshal(body, &document))
			assert.Len(t, document.Resources, 116)
			assert.Equal(t, map[string]any{"href": test.prefix + "/auth/tokens"},
				document.Resources["https://docs.openstack.org/api/openstack-identity/3/rel/auth_tokens"])
			assert.Equal(t, map[string]any{
				"href-template": test.prefix + "/registered_limits/{registered_limit_id}",
				"href-vars": map[string]any{
					"registered_limit_id": "https://docs.openstack.org/api/openstack-identity/3/param/registered_limit_id",
				},
				"hints": map[string]any{"status": "experimental"},
			}, document.Resources["https://docs.openstack.org/api/openstack-identity/3/rel/registered_limit"])
			assert.NotContains(t, document.Resources,
				"https://docs.openstack.org/api/openstack-identity/3/ext/OS-FEDERATION/1.0/rel/saml2")
			assert.Equal(t, map[string]any{"href": test.prefix + "/OS-FEDERATION/saml2/metadata"},
				document.Resources["https://docs.openstack.org/api/openstack-identity/3/ext/OS-FEDERATION/1.0/rel/metadata"])
			assert.Equal(t, http.StatusOK, headStatus)
			assert.Equal(t, responseHeaders.Get("Content-Length"), headHeaders.Get("Content-Length"))
			assert.Empty(t, headBody)
		})
	}
}

func TestIdentityVersionDiscoveryKeepsJSONWhenPreferred(t *testing.T) {
	instance := startServer(t, "")
	for _, accept := range []string{"application/json-home, application/json", "*/*", "text/plain"} {
		t.Run(accept, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, "/identity/v3", "",
				map[string]string{"Accept": accept})

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, "application/json", headers.Get("Content-Type"))
			assert.Contains(t, string(body), `"version"`)
		})
	}
}
