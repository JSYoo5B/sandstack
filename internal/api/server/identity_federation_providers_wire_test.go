package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const federationProvidersPath = "/OS-FEDERATION/identity_providers"

func federationProviderFixture(t *testing.T) (*httptest.Server, *gophercloud.ServiceClient, *domains.Domain, *federation.Mapping) {
	t.Helper()
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	domain, err := domains.Create(t.Context(), client, domains.CreateOpts{Name: "provider owned domain"}).Extract()
	require.NoError(t, err)
	mapping, err := federation.CreateMapping(t.Context(), client, "provider-mapping", federation.CreateMappingOpts{
		Rules: sdkFederationMappingRules("{0}"),
	}).Extract()
	require.NoError(t, err)
	return instance, client, domain, mapping
}

func federationWireJSON(t *testing.T, key string, value any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{key: value})
	require.NoError(t, err)
	return string(data)
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// api/os_federation.py, federation/core.py and federation/backends/sql.py.
func TestIdentityFederationProvidersAndProtocols(t *testing.T) {
	instance, admin, explicitDomain, mapping := federationProviderFixture(t)
	path := federationProvidersPath + "/owned-provider"
	call := func(method, target, payload string, want int) []byte {
		t.Helper()
		status, headers, body := request(t, instance, method, identityPath+target, payload, map[string]string{"X-Auth-Token": admin.TokenID})
		require.Equal(t, want, status, "%s", body)
		if method == http.MethodHead || want == http.StatusNoContent {
			assert.Empty(t, body)
		} else {
			requireJSON(t, headers)
		}
		return body
	}
	created := call(http.MethodPut, path, `{"identity_provider":{"description":"stored%2F+공급자","remote_ids":["urn:z-last","urn:a-first"]}}`, http.StatusCreated)
	var createdBody struct {
		Provider map[string]any `json:"identity_provider"`
	}
	require.NoError(t, json.Unmarshal(created, &createdBody))
	domainID, ok := createdBody.Provider["domain_id"].(string)
	require.True(t, ok)
	require.Regexp(t, `^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, domainID)
	want := map[string]any{"id": "owned-provider", "domain_id": domainID, "enabled": false,
		"description": "stored%2F+공급자", "remote_ids": []string{"urn:z-last", "urn:a-first"}, "authorization_ttl": nil,
		"links": map[string]any{"self": instance.URL + identityPath + path}}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(created))
	autoDomain, err := domains.Get(t.Context(), admin, domainID).Extract()
	require.NoError(t, err)
	assert.Equal(t, domainID, autoDomain.Name)
	assert.True(t, autoDomain.Enabled)
	assert.Equal(t, "Auto generated federated domain for Identity Provider: owned-provider", autoDomain.Description)
	want["remote_ids"] = []string{"urn:a-first", "urn:z-last"}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(call(http.MethodGet, path, "", http.StatusOK)))
	call(http.MethodHead, path, "", http.StatusOK)
	var idpList struct {
		Providers []map[string]any `json:"identity_providers"`
	}
	require.NoError(t, json.Unmarshal(call(http.MethodGet, federationProvidersPath+"?id=owned-provider", "", http.StatusOK), &idpList))
	require.Len(t, idpList.Providers, 1)
	listedProvider := maps.Clone(want)
	listedProvider["links"] = map[string]any{
		"self": instance.URL + identityPath + path, "protocols": instance.URL + identityPath + path + "/protocols",
	}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", listedProvider),
		federationWireJSON(t, "identity_provider", idpList.Providers[0]))
	// A rejected auto-domain creation must not leave an extra domain behind.
	domainPages, err := domains.List(admin, nil).AllPages(t.Context())
	require.NoError(t, err)
	domainBaseline, err := domains.ExtractDomains(domainPages)
	require.NoError(t, err)
	call(http.MethodPut, path, `{"identity_provider":{}}`, http.StatusConflict)
	call(http.MethodPut, federationProvidersPath+"/remote-conflict", `{"identity_provider":{"remote_ids":["urn:a-first"]}}`, http.StatusConflict)
	domainPages, err = domains.List(admin, nil).AllPages(t.Context())
	require.NoError(t, err)
	currentDomains, err := domains.ExtractDomains(domainPages)
	require.NoError(t, err)
	assert.ElementsMatch(t, domainBaseline, currentDomains)
	otherPath := federationProvidersPath + "/explicit-provider"
	call(http.MethodPut, otherPath, fmt.Sprintf(`{"identity_provider":{"domain_id":%q,"enabled":true}}`, explicitDomain.ID), http.StatusCreated)
	updated := call(http.MethodPatch, path, `{"identity_provider":{"remote_ids":["urn:y-new","urn:b-new"],"authorization_ttl":0}}`, http.StatusOK)
	want["remote_ids"], want["authorization_ttl"] = []string{"urn:y-new", "urn:b-new"}, 0
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(updated))
	want["remote_ids"] = []string{"urn:b-new", "urn:y-new"}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(call(http.MethodGet, path, "", http.StatusOK)))
	otherBeforeConflict := call(http.MethodPatch, otherPath, `{"identity_provider":{"remote_ids":["urn:a-first"]}}`, http.StatusOK)
	// Replacement releases remote IDs; a global conflict preserves both providers.
	call(http.MethodPatch, otherPath, `{"identity_provider":{"remote_ids":["urn:y-new"]}}`, http.StatusConflict)
	assert.JSONEq(t, string(otherBeforeConflict), string(call(http.MethodGet, otherPath, "", http.StatusOK)))
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(call(http.MethodGet, path, "", http.StatusOK)))
	longDescription := strings.Repeat("한", 300) + "%2F+literal"
	want["description"] = longDescription
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(call(http.MethodPatch, path,
		federationWireJSON(t, "identity_provider", map[string]any{"description": longDescription}), http.StatusOK)))
	want["description"], want["authorization_ttl"], want["remote_ids"] = nil, nil, []string{}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(call(http.MethodPatch, path,
		`{"identity_provider":{"description":null,"authorization_ttl":null,"remote_ids":null}}`, http.StatusOK)))
	protocolPath := path + "/protocols/saml2"
	protocolPayload := fmt.Sprintf(`{"protocol":{"mapping_id":%q,"remote_id_attribute":"HTTP_REMOTE_ID"}}`, mapping.ID)
	protocol := map[string]any{"id": "saml2", "mapping_id": mapping.ID,
		"links": map[string]any{"self": instance.URL + identityPath + "/protocols/saml2", "identity_provider": instance.URL + identityPath + "/owned-provider"}}
	assert.JSONEq(t, federationWireJSON(t, "protocol", protocol), string(call(http.MethodPut, protocolPath, protocolPayload, http.StatusCreated)))
	conflict := call(http.MethodPut, protocolPath, protocolPayload, http.StatusConflict)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": http.StatusConflict, "title": "Conflict",
		"message": "Conflict occurred attempting to store federation_protocol - Duplicate entry found with ID saml2.",
	}), string(conflict))
	assert.JSONEq(t, federationWireJSON(t, "protocol", protocol), string(call(http.MethodGet, protocolPath, "", http.StatusOK)))
	call(http.MethodHead, protocolPath, "", http.StatusOK)
	listedProtocol := map[string]any{"id": "saml2", "idp_id": "owned-provider", "mapping_id": mapping.ID,
		"remote_id_attribute": "HTTP_REMOTE_ID", "links": protocol["links"]}
	listed := call(http.MethodGet, path+"/protocols", "", http.StatusOK)
	var collection struct {
		Protocols []map[string]any `json:"protocols"`
	}
	require.NoError(t, json.Unmarshal(listed, &collection))
	require.Len(t, collection.Protocols, 1)
	assert.JSONEq(t, federationWireJSON(t, "protocol", listedProtocol), federationWireJSON(t, "protocol", collection.Protocols[0]))
	call(http.MethodPatch, protocolPath, `{"protocol":{"remote_id_attribute":"changed-only"}}`, http.StatusInternalServerError)
	assert.JSONEq(t, federationWireJSON(t, "protocol", protocol), string(call(http.MethodGet, protocolPath, "", http.StatusOK)))
	updatedMapping, err := federation.CreateMapping(t.Context(), admin, "replacement-mapping", federation.CreateMappingOpts{
		Rules: sdkFederationMappingRules("replacement"),
	}).Extract()
	require.NoError(t, err)
	protocol["mapping_id"] = updatedMapping.ID
	assert.JSONEq(t, federationWireJSON(t, "protocol", protocol), string(call(http.MethodPatch, protocolPath,
		fmt.Sprintf(`{"protocol":{"mapping_id":%q,"remote_id_attribute":""}}`, updatedMapping.ID), http.StatusOK)))
	call(http.MethodPatch, protocolPath, `{"protocol":{"remote_id_attribute":null}}`, http.StatusBadRequest)
	listed = call(http.MethodGet, path+"/protocols", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(listed, &collection))
	require.Len(t, collection.Protocols, 1)
	listedProtocol["mapping_id"], listedProtocol["remote_id_attribute"] = updatedMapping.ID, ""
	assert.JSONEq(t, federationWireJSON(t, "protocol", listedProtocol),
		federationWireJSON(t, "protocol", collection.Protocols[0]))
	call(http.MethodDelete, protocolPath, "", http.StatusNoContent)
	call(http.MethodGet, protocolPath, "", http.StatusNotFound)
	// A disabled provider still accepts stored protocol CRUD; null is list-only.
	call(http.MethodPut, protocolPath, fmt.Sprintf(`{"protocol":{"mapping_id":%q}}`, mapping.ID), http.StatusCreated)
	listed = call(http.MethodGet, path+"/protocols", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(listed, &collection))
	require.Len(t, collection.Protocols, 1)
	assert.Contains(t, collection.Protocols[0], "remote_id_attribute")
	assert.Nil(t, collection.Protocols[0]["remote_id_attribute"])
	call(http.MethodDelete, path, "", http.StatusNoContent)
	call(http.MethodGet, path, "", http.StatusNotFound)
	call(http.MethodGet, protocolPath, "", http.StatusNotFound)
	remainingDomain, err := domains.Get(t.Context(), admin, domainID).Extract()
	require.NoError(t, err)
	assert.Equal(t, autoDomain, remainingDomain)
	stillMapping, err := federation.GetMapping(t.Context(), admin, mapping.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, mapping, stillMapping)
	// Deleting an explicit associated domain cascades providers and protocols.
	otherProtocol := otherPath + "/protocols/saml2"
	call(http.MethodPut, otherProtocol, protocolPayload, http.StatusCreated)
	disabled := false
	_, err = domains.Update(t.Context(), admin, explicitDomain.ID, domains.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	call(http.MethodGet, otherProtocol, "", http.StatusOK)
	require.NoError(t, domains.Delete(t.Context(), admin, explicitDomain.ID).ExtractErr())
	call(http.MethodGet, otherPath, "", http.StatusNotFound)
	call(http.MethodGet, otherProtocol, "", http.StatusNotFound)
}

func TestIdentityFederationProviderSchemaPolicyAndLookupOrdering(t *testing.T) {
	instance, admin, domain, mapping := federationProviderFixture(t)
	path := federationProvidersPath + "/policy-provider"
	member := authenticate(t, instance).Token()
	status, defaultBody := keystoneRequest(t, instance, admin.TokenID, http.MethodPut,
		federationProvidersPath+"/empty-root-provider", `{}`)
	require.Equal(t, http.StatusCreated, status, "%s", defaultBody)
	var defaults struct {
		Provider map[string]any `json:"identity_provider"`
	}
	require.NoError(t, json.Unmarshal(defaultBody, &defaults))
	assert.Equal(t, false, defaults.Provider["enabled"])
	assert.Nil(t, defaults.Provider["description"])
	assert.Nil(t, defaults.Provider["authorization_ttl"])
	assert.Equal(t, []any{}, defaults.Provider["remote_ids"])
	require.NotEmpty(t, defaults.Provider["domain_id"])
	for _, test := range []struct{ method, target, payload string }{
		{http.MethodPut, path, `{"identity_provider":{"domain_id":42}}`},
		{http.MethodPut, path, `{"identity_provider":{"remote_ids":["duplicate","duplicate"]}}`},
		{http.MethodPut, path, `{"identity_provider":{"remote_ids":[null]}}`},
		{http.MethodPut, path, `{"identity_provider":{"authorization_ttl":-1}}`},
		{http.MethodPatch, path, `{"identity_provider":{}}`},
		{http.MethodPatch, path, `{"identity_provider":{"domain_id":"default"}}`},
		{http.MethodPut, path + "/protocols/saml2", `{"protocol":{}}`},
		{http.MethodPatch, path + "/protocols/saml2", `{"protocol":{"remote_id_attribute":null}}`},
	} {
		// Modern request schema decorators execute before action policy and lookup.
		for _, token := range []string{admin.TokenID, member} {
			status, body := keystoneRequest(t, instance, token, test.method, test.target, test.payload)
			require.Equal(t, http.StatusBadRequest, status, "%s: %s", test.payload, body)
		}
	}
	for _, target := range []struct{ method, path string }{{http.MethodPut, path}, {http.MethodPatch, path}} {
		status, body := keystoneRequest(t, instance, member, target.method, target.path, `{"identity_provider":{"enabled":false}}`)
		require.Equal(t, http.StatusForbidden, status, "%s", body)
	}
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut, path,
		fmt.Sprintf(`{"identity_provider":{"domain_id":%q,"description":null,"remote_ids":null,"authorization_ttl":null}}`, domain.ID))
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var actual struct {
		Provider map[string]any `json:"identity_provider"`
	}
	require.NoError(t, json.Unmarshal(body, &actual))
	want := map[string]any{"id": "policy-provider", "domain_id": domain.ID, "enabled": false, "description": nil,
		"authorization_ttl": nil, "remote_ids": []string{},
		"links": map[string]any{"self": instance.URL + identityPath + path}}
	assert.JSONEq(t, federationWireJSON(t, "identity_provider", want), string(body))
	// Missing mappings are checked before a missing parent/protocol; a valid
	// mapping allows the more specific missing provider/protocol result.
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		missingProtocol := federationProvidersPath + "/missing-provider/protocols/saml2"
		status, body := keystoneRequest(t, instance, admin.TokenID, method, missingProtocol, `{"protocol":{"mapping_id":"missing-mapping"}}`)
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Contains(t, string(body), "Invalid mapping id: missing-mapping")
		status, body = keystoneRequest(t, instance, admin.TokenID, method, missingProtocol,
			fmt.Sprintf(`{"protocol":{"mapping_id":%q}}`, mapping.ID))
		require.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch,
		federationProvidersPath+"/missing-provider/protocols/saml2", `{"protocol":{"remote_id_attribute":"only-attribute"}}`)
	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodGet, federationProvidersPath+"/missing-provider/protocols", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var protocols struct {
		Protocols []any `json:"protocols"`
	}
	require.NoError(t, json.Unmarshal(body, &protocols))
	assert.NotNil(t, protocols.Protocols)
	assert.Empty(t, protocols.Protocols)
	for _, query := range []string{"?id=policy-provider", "?enabled=false&id=policy-provider"} {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodGet, federationProvidersPath+query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var list struct {
			Providers []map[string]any `json:"identity_providers"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		require.Len(t, list.Providers, 1)
		listed := maps.Clone(want)
		listed["links"] = map[string]any{
			"self": instance.URL + identityPath + path, "protocols": instance.URL + identityPath + path + "/protocols",
		}
		assert.JSONEq(t, federationWireJSON(t, "identity_provider", listed), federationWireJSON(t, "identity_provider", list.Providers[0]))
	}
	reader := createGrantUser(t, instance, admin.TokenID, "provider-system-reader", "default")
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPut, "/system/users/"+reader+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, systemReader, body := scopedUserToken(t, instance, reader, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	protocolPath := path + "/protocols/saml2"
	protocolPayload := fmt.Sprintf(`{"protocol":{"mapping_id":%q}}`, mapping.ID)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPut, protocolPath, protocolPayload)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	for _, target := range []string{path, federationProvidersPath, protocolPath, path + "/protocols"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, body := keystoneRequest(t, instance, systemReader, method, target, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			status, body = keystoneRequest(t, instance, member, method, target, "")
			require.Equal(t, http.StatusForbidden, status, "%s", body)
		}
	}
	for _, test := range []struct{ method, path, payload, action string }{
		{http.MethodPut, path, `{"identity_provider":{}}`, "identity:create_identity_provider"},
		{http.MethodPatch, path, `{"identity_provider":{"enabled":true}}`, "identity:update_identity_provider"},
		{http.MethodDelete, path, "", "identity:delete_identity_provider"},
		{http.MethodPut, protocolPath, protocolPayload, "identity:create_protocol"},
		{http.MethodPatch, protocolPath, protocolPayload, "identity:update_protocol"},
		{http.MethodDelete, protocolPath, "", "identity:delete_protocol"},
	} {
		status, body := keystoneRequest(t, instance, systemReader, test.method, test.path, test.payload)
		require.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, test.action), string(body))
	}
	for _, token := range []string{"", "invalid-token"} {
		status, body := keystoneRequest(t, instance, token, http.MethodGet, path, "")
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	fresh := issueAdminToken(t, instance, "").ID
	for _, target := range []string{path, protocolPath} {
		status, body := keystoneRequest(t, instance, fresh, http.MethodGet, target, "")
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
}
