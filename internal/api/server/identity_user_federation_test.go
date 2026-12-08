package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func userFederationFixture(t *testing.T) (*httptest.Server, *gophercloud.ServiceClient, string) {
	t.Helper()
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	mapping, err := federation.CreateMapping(t.Context(), admin, "user-association-mapping", federation.CreateMappingOpts{Rules: sdkFederationMappingRules("{0}")}).Extract()
	require.NoError(t, err)
	idp := "user-association-provider"
	createUserFederationProvider(t, instance, admin, idp, mapping.ID)
	return instance, admin, idp
}

func createUserFederationProvider(t *testing.T, instance *httptest.Server, admin *gophercloud.ServiceClient, idp, mappingID string) {
	t.Helper()
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut, federationProvidersPath+"/"+idp,
		`{"identity_provider":{"domain_id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	for _, protocol := range []string{"saml2", "oidc"} {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut,
			federationProvidersPath+"/"+idp+"/protocols/"+protocol, fmt.Sprintf(`{"protocol":{"mapping_id":%q}}`, mappingID))
		require.Equal(t, http.StatusCreated, status, "%s", body)
	}
}

func userFederated(idp, protocol, unique string) []any {
	return []any{map[string]any{"idp_id": idp, "protocols": []any{map[string]any{"protocol_id": protocol, "unique_id": unique}}}}
}

func assertUserFederated(t *testing.T, want, actual any) {
	t.Helper()
	expected, err := json.Marshal(want)
	require.NoError(t, err)
	received, err := json.Marshal(actual)
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(received))
}

func listFederatedUsers(t *testing.T, admin *gophercloud.ServiceClient, opts users.ListOpts) []users.User {
	t.Helper()
	pages, err := users.List(admin, opts).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := users.ExtractUsers(pages)
	require.NoError(t, err)
	for _, user := range listed {
		assert.NotContains(t, user.Extra, "federated")
	}
	return listed
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 identity/core.py
// validates references first; shadow_backends/base.py canonicalizes GET only.
func TestGophercloudManagesLocalUserFederationAssociations(t *testing.T) {
	instance, admin, idp := userFederationFixture(t)
	submitted := []any{
		map[string]any{"idp_id": idp, "protocols": []any{map[string]any{"protocol_id": "saml2", "unique_id": "first%2F+", "echo_protocol": 42}}, "echo_only": "kept on POST"},
		map[string]any{"idp_id": idp, "protocols": []any{map[string]any{"protocol_id": "oidc", "unique_id": "second"}}},
	}
	created, err := users.Create(t.Context(), admin, users.CreateOpts{Name: "associated-local-user", DomainID: "default", Password: grantUserPassword,
		Extra: map[string]any{"federated": submitted},
	}).Extract()
	require.NoError(t, err)
	assertUserFederated(t, submitted, created.Extra["federated"])
	canonical := []any{map[string]any{"idp_id": idp, "protocols": []any{
		map[string]any{"protocol_id": "saml2", "unique_id": "first%2F+"}, map[string]any{"protocol_id": "oidc", "unique_id": "second"},
	}}}
	read, err := users.Get(t.Context(), admin, created.ID).Extract()
	require.NoError(t, err)
	groups, ok := read.Extra["federated"].([]any)
	require.True(t, ok)
	require.Len(t, groups, 1)
	group, ok := groups[0].(map[string]any)
	require.True(t, ok)
	assert.Len(t, group, 2)
	assert.Equal(t, idp, group["idp_id"])
	assert.ElementsMatch(t, canonical[0].(map[string]any)["protocols"], group["protocols"])
	assertPatchFederated := func(result users.UpdateResult, want any) {
		t.Helper()
		var response struct {
			User struct {
				Federated any `json:"federated"`
			} `json:"user"`
		}
		require.NoError(t, result.Result.ExtractInto(&response))
		assertUserFederated(t, want, response.User.Federated)
	}
	sdkPatchBaseline := func(user *users.User) users.User {
		baseline := *user
		baseline.Extra = make(map[string]any, len(user.Extra))
		for key, value := range user.Extra {
			baseline.Extra[key] = value
		}
		// The native PATCH extra object makes the pinned SDK omit unknown
		// top-level fields from User.Extra. Check federated via raw extraction.
		delete(baseline.Extra, "federated")
		return baseline
	}
	baseline := sdkPatchBaseline(read)
	emptyResult := users.Update(t.Context(), admin, created.ID, users.UpdateOpts{Extra: map[string]any{"federated": []any{}}})
	emptyPatch, err := emptyResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, &baseline, emptyPatch)
	assertPatchFederated(emptyResult, read.Extra["federated"])
	// Only one link participates in the name-setter regression: SQL does not
	// promise which association is first when several links exist.
	_, err = users.Update(t.Context(), admin, created.ID, users.UpdateOpts{
		Extra: map[string]any{"federated": userFederated(idp, "saml2", "rename-source")},
	}).Extract()
	require.NoError(t, err)
	single, err := users.Get(t.Context(), admin, created.ID).Extract()
	require.NoError(t, err)
	baseline = sdkPatchBaseline(single)
	renameResult := users.Update(t.Context(), admin, created.ID, users.UpdateOpts{Name: "display-only-name"})
	renamed, err := renameResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, &baseline, renamed)
	assertPatchFederated(renameResult, single.Extra["federated"])
	matches := listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, ProtocolID: "saml2", UniqueID: "rename-source", Name: "display-only-name"})
	require.Len(t, matches, 1)
	assert.Equal(t, created.ID, matches[0].ID)
	assert.Equal(t, created.Name, matches[0].Name)
	replacement := userFederated(idp, "saml2", "replacement%2F+")
	replacement[0].(map[string]any)["echo_patch"] = true
	updateResult := users.Update(t.Context(), admin, created.ID, users.UpdateOpts{Name: "renamed-local-user", Extra: map[string]any{"federated": replacement}})
	updated, err := updateResult.Extract()
	require.NoError(t, err)
	baseline.Name = "renamed-local-user"
	assert.Equal(t, &baseline, updated)
	assertPatchFederated(updateResult, replacement)
	current, err := users.Get(t.Context(), admin, created.ID).Extract()
	require.NoError(t, err)
	assertUserFederated(t, userFederated(idp, "saml2", "replacement%2F+"), current.Extra["federated"])
	authenticateLocal := func(id string) {
		t.Helper()
		provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
			IdentityEndpoint: instance.URL + identityPath, UserID: id, Password: grantUserPassword,
		})
		require.NoError(t, err)
		issued, ok := provider.GetAuthResult().(tokens.CreateResult)
		require.True(t, ok)
		var response struct {
			Token map[string]any `json:"token"`
		}
		require.NoError(t, issued.Result.ExtractInto(&response))
		assert.NotContains(t, response.Token, "OS-FEDERATION")
		assert.Equal(t, []any{"password"}, response.Token["methods"])
	}
	authenticateLocal(created.ID)
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodDelete, federationProvidersPath+"/"+idp+"/protocols/saml2", "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	withoutLinks, err := users.Get(t.Context(), admin, created.ID).Extract()
	require.NoError(t, err)
	assert.NotContains(t, withoutLinks.Extra, "federated")
	assert.Equal(t, current.Name, withoutLinks.Name)
	authenticateLocal(created.ID)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPut, federationProvidersPath+"/"+idp+"/protocols/saml2",
		`{"protocol":{"mapping_id":"user-association-mapping"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	_, err = users.Update(t.Context(), admin, created.ID, users.UpdateOpts{Extra: map[string]any{"federated": userFederated(idp, "saml2", "reusable")}}).Extract()
	require.NoError(t, err)
	require.NoError(t, users.Delete(t.Context(), admin, created.ID).ExtractErr())
	recreated, err := users.Create(t.Context(), admin, users.CreateOpts{Name: "reused-association", DomainID: "default", Password: grantUserPassword,
		Extra: map[string]any{"federated": userFederated(idp, "saml2", "reusable")},
	}).Extract()
	require.NoError(t, err)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodDelete, federationProvidersPath+"/"+idp, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	surviving, err := users.Get(t.Context(), admin, recreated.ID).Extract()
	require.NoError(t, err)
	assert.NotContains(t, surviving.Extra, "federated")
	assert.Equal(t, recreated.Name, surviving.Name)
	authenticateLocal(recreated.ID)
}

func TestIdentityUserFederationValidationAndPartialPersistence(t *testing.T) {
	instance, admin, idp := userFederationFixture(t)
	create := func(name string, links []any, want int) []byte {
		t.Helper()
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPost, "/users",
			federationWireJSON(t, "user", map[string]any{"name": name, "domain_id": "default", "federated": links}))
		require.Equal(t, want, status, "%s", body)
		return body
	}
	get := func(id string) *users.User {
		t.Helper()
		user, err := users.Get(t.Context(), admin, id).Extract()
		require.NoError(t, err)
		return user
	}
	for _, test := range []struct{ name, idp, protocol, message string }{
		{"missing-idp", "missing-provider", "saml2", "Could not find Identity Provider: missing-provider"},
		{"missing-protocol", idp, "missing-protocol", "Could not find federated protocol missing-protocol for Identity Provider: " + idp + "."},
	} {
		links := append(userFederated(idp, "saml2", "must-not-persist"), userFederated(test.idp, test.protocol, "invalid")...)
		body := create(test.name, links, http.StatusBadRequest)
		assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{"code": 400, "title": "Bad Request", "message": test.message}), string(body))
		assert.Empty(t, listFederatedUsers(t, admin, users.ListOpts{Name: test.name, DomainID: "default"}))
	}
	duplicated := append(userFederated(idp, "saml2", "partial-create"), userFederated(idp, "saml2", "partial-create")...)
	create("partial-create-user", duplicated, http.StatusConflict)
	partial := listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, ProtocolID: "saml2", UniqueID: "partial-create"})
	require.Len(t, partial, 1)
	assert.Equal(t, "partial-create-user", partial[0].Name)
	assertUserFederated(t, userFederated(idp, "saml2", "partial-create"), get(partial[0].ID).Extra["federated"])
	create("global-conflict-user", userFederated(idp, "saml2", "partial-create"), http.StatusConflict)
	bare := listFederatedUsers(t, admin, users.ListOpts{Name: "global-conflict-user", DomainID: "default"})
	require.Len(t, bare, 1)
	assert.NotContains(t, get(bare[0].ID).Extra, "federated")
	require.NoError(t, users.Delete(t.Context(), admin, partial[0].ID).ExtractErr())
	_, err := users.Update(t.Context(), admin, bare[0].ID, users.UpdateOpts{Extra: map[string]any{"federated": userFederated(idp, "saml2", "partial-create")}}).Extract()
	require.NoError(t, err)
	longUnique := strings.Repeat("界", 255)
	create("unicode-boundary-user", userFederated(idp, "oidc", longUnique), http.StatusCreated)
	boundary := listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, UniqueID: longUnique})
	require.Len(t, boundary, 1)
	assertUserFederated(t, userFederated(idp, "oidc", longUnique), get(boundary[0].ID).Extra["federated"])
	tooLong := append(userFederated(idp, "saml2", "length-prefix"), userFederated(idp, "oidc", longUnique+"界")...)
	create("partial-length-user", tooLong, http.StatusBadRequest)
	prefix := listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, UniqueID: "length-prefix"})
	require.Len(t, prefix, 1)
	assertUserFederated(t, userFederated(idp, "saml2", "length-prefix"), get(prefix[0].ID).Extra["federated"])
	before := get(boundary[0].ID)
	invalid := append(userFederated(idp, "saml2", "not-created"), userFederated("missing-provider", "oidc", "invalid")...)
	_, err = users.Update(t.Context(), admin, before.ID, users.UpdateOpts{Name: "must-not-persist", Extra: map[string]any{"federated": invalid}}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.Equal(t, before, get(before.ID))
	replacement := append(userFederated(idp, "saml2", "patch-prefix"), userFederated(idp, "saml2", "patch-prefix")...)
	_, err = users.Update(t.Context(), admin, before.ID, users.UpdateOpts{Name: "persisted-patch-name", Extra: map[string]any{"federated": replacement}}).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	after := get(before.ID)
	assert.Equal(t, "persisted-patch-name", after.Name)
	assertUserFederated(t, userFederated(idp, "saml2", "patch-prefix"), after.Extra["federated"])
	assert.Empty(t, listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, UniqueID: longUnique}))
	// The old tuple was committed as deleted even though replacement later failed.
	create("released-old-tuple", userFederated(idp, "oidc", longUnique), http.StatusCreated)
	for _, id := range []string{bare[0].ID, prefix[0].ID, after.ID} {
		require.NoError(t, users.Delete(t.Context(), admin, id).ExtractErr())
	}
	assert.Empty(t, listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, UniqueID: "patch-prefix"}))
}

func TestIdentityUserFederationListFiltersUseOneAssociationAndQueryOrder(t *testing.T) {
	instance, admin, idp := userFederationFixture(t)
	secondIDP := "second-user-provider"
	createUserFederationProvider(t, instance, admin, secondIDP, "user-association-mapping")
	links := append(userFederated(idp, "saml2", "alpha"), userFederated(secondIDP, "oidc", "beta")...)
	created, err := users.Create(t.Context(), admin, users.CreateOpts{Name: "federation-filter-user", DomainID: "default", Password: grantUserPassword,
		Extra: map[string]any{"federated": links},
	}).Extract()
	require.NoError(t, err)
	matches := listFederatedUsers(t, admin, users.ListOpts{IdPID: idp, ProtocolID: "saml2", UniqueID: "alpha"})
	require.Len(t, matches, 1)
	assert.Equal(t, created.ID, matches[0].ID)
	for _, opts := range []users.ListOpts{
		{IdPID: idp, ProtocolID: "oidc"}, {IdPID: idp, UniqueID: "beta"}, {IdPID: "unknown-provider"},
		{Filters: map[string]string{"idp_id__contains": "user-association"}},
	} {
		assert.Empty(t, listFederatedUsers(t, admin, opts))
	}
	exactComparator := listFederatedUsers(t, admin, users.ListOpts{Filters: map[string]string{"idp_id__contains": idp}})
	require.Len(t, exactComparator, 1)
	assert.Equal(t, created.ID, exactComparator[0].ID)
	byName := listFederatedUsers(t, admin, users.ListOpts{Name: created.Name, DomainID: "default"})
	require.Len(t, byName, 2)
	for _, user := range byName {
		assert.Equal(t, created.ID, user.ID)
	}
	for _, test := range []struct {
		query string
		count int
	}{
		{"idp_id=" + url.QueryEscape(idp) + "&name=" + url.QueryEscape(created.Name), 1},
		{"name=" + url.QueryEscape(created.Name) + "&idp_id=" + url.QueryEscape(idp), 0},
	} {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodGet, "/users?"+test.query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Users []map[string]any `json:"users"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		assert.Len(t, listed.Users, test.count)
		for _, user := range listed.Users {
			assert.NotContains(t, user, "federated")
			assert.Equal(t, created.ID, user["id"])
		}
	}
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodDelete, federationProvidersPath+"/"+secondIDP, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	remaining, err := users.Get(t.Context(), admin, created.ID).Extract()
	require.NoError(t, err)
	assertUserFederated(t, userFederated(idp, "saml2", "alpha"), remaining.Extra["federated"])
	assert.Empty(t, listFederatedUsers(t, admin, users.ListOpts{IdPID: secondIDP}))
}

func TestIdentityUserFederationPreservesLargeIntegerEcho(t *testing.T) {
	instance, admin, idp := userFederationFixture(t)
	const integer = "123456789012345678901"
	checkEcho := func(body []byte) string {
		t.Helper()
		var response struct {
			User struct {
				ID        string `json:"id"`
				Federated []struct {
					Protocols []map[string]any `json:"protocols"`
				} `json:"federated"`
			} `json:"user"`
		}
		decoder := json.NewDecoder(strings.NewReader(string(body)))
		decoder.UseNumber()
		require.NoError(t, decoder.Decode(&response))
		require.Len(t, response.User.Federated, 1)
		require.Len(t, response.User.Federated[0].Protocols, 1)
		number, ok := response.User.Federated[0].Protocols[0]["echo_number"].(json.Number)
		require.True(t, ok)
		assert.Equal(t, integer, number.String())
		return response.User.ID
	}
	links := func(unique string) string {
		return fmt.Sprintf(`[{"idp_id":%q,"protocols":[{"protocol_id":"saml2","unique_id":%q,"echo_number":%s}]}]`, idp, unique, integer)
	}
	status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPost, "/users",
		`{"user":{"name":"precise-fed-echo","domain_id":"default","federated":`+links("number-create")+`}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	id := checkEcho(body)
	require.NotEmpty(t, id)
	status, body = keystoneRequest(t, instance, admin.TokenID, http.MethodPatch, "/users/"+id,
		`{"user":{"federated":`+links("number-update")+`}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, id, checkEcho(body))
	current, err := users.Get(t.Context(), admin, id).Extract()
	require.NoError(t, err)
	assertUserFederated(t, userFederated(idp, "saml2", "number-update"), current.Extra["federated"])
}
