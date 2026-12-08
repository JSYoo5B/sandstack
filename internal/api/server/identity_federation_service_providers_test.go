package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const federationServiceProvidersPath = "/OS-FEDERATION/service_providers"
const wireServiceProviderURLs = `"auth_url":"https://remote.example.test/auth","sp_url":"https://remote.example.test/sp"`

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// api/os_federation.py ServiceProviderResource and federation/backends/sql.py.
func TestIdentityFederationServiceProviderCRUD(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	id := "stored-sp%2F+한글 space"
	path := federationServiceProvidersPath + "/" + url.PathEscape(id)
	call := func(method, target, payload string, status int) []byte {
		t.Helper()
		code, headers, body := request(t, instance, method, identityPath+target, payload, map[string]string{"X-Auth-Token": admin.TokenID})
		require.Equal(t, status, code, "%s", body)
		if method == http.MethodHead || status == http.StatusNoContent {
			assert.Empty(t, body)
		} else {
			requireJSON(t, headers)
		}
		return body
	}
	payload := `{"service_provider":{` + wireServiceProviderURLs + `}}`
	created := call(http.MethodPut, path, payload, http.StatusCreated)
	want := map[string]any{"id": id, "auth_url": "https://remote.example.test/auth", "sp_url": "https://remote.example.test/sp",
		"enabled": false, "description": nil, "relay_state_prefix": "ss:mem:",
		"links": map[string]any{"self": instance.URL + identityPath + federationServiceProvidersPath + "/" + id}}
	expect := func(body []byte) {
		t.Helper()
		assert.JSONEq(t, federationWireJSON(t, "service_provider", want), string(body))
	}
	expect(created)
	expect(call(http.MethodGet, path, "", http.StatusOK))
	call(http.MethodHead, path, "", http.StatusOK)
	call(http.MethodPut, path, payload, http.StatusConflict)
	want["auth_url"] = "custom+scheme:literal%2F+endpoint"
	want["description"] = strings.Repeat("한", 300) + "%2F+literal"
	expect(call(http.MethodPatch, path, federationWireJSON(t, "service_provider", map[string]any{
		"auth_url": want["auth_url"], "description": want["description"],
	}), http.StatusOK))
	want["enabled"], want["relay_state_prefix"] = true, strings.Repeat("界", 256)
	expect(call(http.MethodPatch, path, federationWireJSON(t, "service_provider", map[string]any{
		"enabled": true, "relay_state_prefix": want["relay_state_prefix"],
	}), http.StatusOK))
	for _, test := range []struct {
		attributes map[string]any
		status     int
	}{
		{map[string]any{"relay_state_prefix": strings.Repeat("界", 257), "description": "must not persist"}, http.StatusBadRequest},
		{map[string]any{"relay_state_prefix": nil, "description": "must not persist"}, http.StatusInternalServerError},
		{map[string]any{"enabled": "true", "description": "must not persist"}, http.StatusInternalServerError},
	} {
		call(http.MethodPatch, path, federationWireJSON(t, "service_provider", test.attributes), test.status)
		expect(call(http.MethodGet, path, "", http.StatusOK))
	}
	want["description"], want["relay_state_prefix"] = nil, ""
	expect(call(http.MethodPatch, path, `{"service_provider":{"description":null,"relay_state_prefix":""}}`, http.StatusOK))
	query := url.Values{"id": {id}, "enabled": {"true"}}
	listed := call(http.MethodGet, federationServiceProvidersPath+"?"+query.Encode(), "", http.StatusOK)
	var list struct {
		Providers []json.RawMessage `json:"service_providers"`
	}
	require.NoError(t, json.Unmarshal(listed, &list))
	require.Len(t, list.Providers, 1)
	assert.JSONEq(t, federationWireJSON(t, "service_provider", want), `{"service_provider":`+string(list.Providers[0])+`}`)
	call(http.MethodHead, federationServiceProvidersPath, "", http.StatusOK)
	call(http.MethodDelete, path, "", http.StatusNoContent)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPatch} {
		call(method, path, `{"service_provider":{"description":"missing"}}`, http.StatusNotFound)
	}
	// SQL character bounds count codepoints, while the path remains one segment.
	for _, length := range []int{64, 65} {
		target := federationServiceProvidersPath + "/" + url.PathEscape(strings.Repeat("界", length))
		status := http.StatusCreated
		if length == 65 {
			status = http.StatusBadRequest
		}
		call(http.MethodPut, target, payload, status)
	}
}

func TestIdentityFederationServiceProviderSchemaAndPolicies(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	member := authenticate(t, instance).Token()
	path := federationServiceProvidersPath + "/policy-sp"
	for _, test := range []struct{ method, payload string }{
		{http.MethodPut, `{}`}, {http.MethodPut, `{"service_provider":{}}`},
		{http.MethodPut, `{"service_provider":{"auth_url":"missing scheme","sp_url":"https://remote.example.test/sp"}}`},
		{http.MethodPut, `{"service_provider":{"auth_url":"scheme:","sp_url":"https://remote.example.test/sp"}}`},
		{http.MethodPut, `{"service_provider":{` + wireServiceProviderURLs + `,"unknown":true}}`},
		{http.MethodPatch, `{"service_provider":{}}`},
		{http.MethodPatch, `{"service_provider":{"enabled":null}}`},
		{http.MethodPatch, `{"service_provider":{"id":"caller-id"}}`},
	} {
		for _, token := range []string{admin.TokenID, member} {
			status, body := keystoneRequest(t, instance, token, test.method, path, test.payload)
			require.Equal(t, http.StatusBadRequest, status, "%s: %s", test.payload, body)
		}
	}
	// URL syntax is the native prefix regex, with a225-codepoint maximum.
	longURL := "x:" + strings.Repeat("a", 223)
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut, path,
		federationWireJSON(t, "service_provider", map[string]any{"auth_url": longURL, "sp_url": "x:sp"}))
	require.Equal(t, http.StatusCreated, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, path,
		federationWireJSON(t, "service_provider", map[string]any{"auth_url": longURL + "a"}))
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	reader := createGrantUser(t, instance, admin.TokenID, "service-provider-reader", "default")
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPut, "/system/users/"+reader+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, systemReader, body := scopedUserToken(t, instance, reader, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	for _, target := range []string{path, federationServiceProvidersPath} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, body := keystoneRequest(t, instance, systemReader, method, target, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			status, body = keystoneRequest(t, instance, member, method, target, "")
			require.Equal(t, http.StatusForbidden, status, "%s", body)
		}
	}
	for _, test := range []struct{ method, payload, action string }{
		{http.MethodPut, `{"service_provider":{` + wireServiceProviderURLs + `}}`, "identity:create_service_provider"},
		{http.MethodPatch, `{"service_provider":{"description":"denied"}}`, "identity:update_service_provider"},
		{http.MethodDelete, "", "identity:delete_service_provider"},
	} {
		for _, token := range []string{systemReader, member} {
			status, body := keystoneRequest(t, instance, token, test.method, path, test.payload)
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, test.action), string(body))
		}
	}
	for _, token := range []string{"", "invalid-token"} {
		status, body := keystoneRequest(t, instance, token, http.MethodGet, path, "")
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	fresh := issueAdminToken(t, instance, "").ID
	status, body = keystoneRequest(t, instance, fresh, http.MethodGet, path, "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func TestIdentityTokensDynamicallyProjectEnabledServiceProviders(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	enabled := true
	reader, err := users.Create(t.Context(), admin, users.CreateOpts{
		Name: "sp-projection-reader", DomainID: "default", Password: grantUserPassword, Enabled: &enabled,
	}).Extract()
	require.NoError(t, err)
	for _, grant := range []roles.AssignOpts{{UserID: reader.ID, System: true}, {UserID: reader.ID, DomainID: "default"}} {
		require.NoError(t, roles.Assign(t.Context(), admin, readerRoleID, grant).ExtractErr())
	}
	project := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	subjects := map[string]*gophercloud.ProviderClient{"project": project, "unscoped": unscoped}
	for name, scope := range map[string]*gophercloud.AuthScope{"domain": {DomainID: "default"}, "system": {System: true}} {
		provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
			IdentityEndpoint: instance.URL + identityPath, UserID: reader.ID, Password: grantUserPassword, Scope: scope,
		})
		require.NoError(t, err)
		subjects[name] = provider
	}
	read := func(tokenID, query string) map[string]any {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, tokensPath+query, "",
			map[string]string{"X-Auth-Token": admin.TokenID, "X-Subject-Token": tokenID})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.Equal(t, tokenID, headers.Get("X-Subject-Token"))
		var result struct {
			Token map[string]any `json:"token"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		require.NotNil(t, result.Token)
		return result.Token
	}
	baseline := map[string]map[string]any{}
	for name, provider := range subjects {
		sdkRead := tokens.Get(t.Context(), admin, provider.Token())
		require.NoError(t, sdkRead.Err)
		baseline[name] = read(provider.Token(), "")
		assert.NotContains(t, baseline[name], "service_providers")
	}
	check := func(want []map[string]any) {
		t.Helper()
		for name, provider := range subjects {
			for _, query := range []string{"", "?nocatalog=false"} {
				current := read(provider.Token(), query)
				if len(want) == 0 {
					assert.NotContains(t, current, "service_providers")
				} else {
					rawProviders, ok := current["service_providers"].([]any)
					require.True(t, ok)
					expected := make([]any, len(want))
					for index, item := range want {
						expected[index] = item
					}
					assert.ElementsMatch(t, expected, rawProviders)
				}
				delete(current, "service_providers")
				expected := make(map[string]any, len(baseline[name]))
				for key, value := range baseline[name] {
					expected[key] = value
				}
				if query != "" {
					delete(expected, "catalog")
					assert.NotContains(t, current, "catalog")
				}
				assert.Equal(t, expected, current, "scope %s query %s", name, query)
			}
		}
	}
	check(nil)
	path := federationServiceProvidersPath + "/dynamic-sp"
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut, path,
		`{"service_provider":{`+wireServiceProviderURLs+`,"enabled":true,"description":"not projected","relay_state_prefix":"not projected"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	projected := map[string]any{"id": "dynamic-sp", "auth_url": "https://remote.example.test/auth", "sp_url": "https://remote.example.test/sp"}
	check([]map[string]any{projected})
	freshProject := authenticate(t, instance)
	freshUnscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, provider := range []*gophercloud.ProviderClient{freshProject, freshUnscoped} {
		issued, ok := provider.GetAuthResult().(tokens.CreateResult)
		require.True(t, ok)
		var projection struct {
			Providers []map[string]any `json:"service_providers"`
		}
		require.NoError(t, issued.ExtractInto(&projection))
		assert.Equal(t, []map[string]any{projected}, projection.Providers)
	}
	status, body = keystoneRequest(t, instance, project.Token(), http.MethodGet, path, "")
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPut, federationServiceProvidersPath+"/disabled-sp",
		`{"service_provider":{`+wireServiceProviderURLs+`}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	check([]map[string]any{projected})
	projected["auth_url"], projected["sp_url"] = "https://changed.example.test/auth", "https://changed.example.test/sp"
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, path,
		federationWireJSON(t, "service_provider", map[string]any{"auth_url": projected["auth_url"], "sp_url": projected["sp_url"]}))
	require.Equal(t, http.StatusOK, status, "%s", body)
	check([]map[string]any{projected})
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, path, `{"service_provider":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	check(nil)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, path, `{"service_provider":{"enabled":true}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	check([]map[string]any{projected})
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodDelete, path, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	check(nil)
}
