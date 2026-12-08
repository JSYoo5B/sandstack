package conformance

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityFederationServiceProviders(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()
	root := identity.ServiceURL("OS-FEDERATION", "service_providers")
	firstID := env.Name("first-sp")
	secondID := env.Name("second-sp")
	firstAuth := "https://conformance.example.test/first/v3"
	firstAssertion := "https://conformance.example.test/first/assertion"
	secondAuth := "https://conformance.example.test/second/v3"
	secondAssertion := "https://conformance.example.test/second/assertion"

	request := func(client *gophercloud.ServiceClient, method, path string, body any, status int) map[string]any {
		t.Helper()
		var response map[string]any
		opts := &gophercloud.RequestOpts{OkCodes: []int{status}, JSONBody: body}
		if method != http.MethodHead && status >= 200 && status < 300 && status != http.StatusNoContent {
			opts.JSONResponse = &response
		}
		_, err := client.Request(ctx, method, path, opts)
		require.NoError(t, err, "%s stored federation service provider", method)
		return response
	}
	provider := func(client *gophercloud.ServiceClient, method, id string, body map[string]any, status int) map[string]any {
		t.Helper()
		var wrapped any
		if body != nil {
			wrapped = map[string]any{"service_provider": body}
		}
		response := request(client, method, root+"/"+url.PathEscape(id), wrapped, status)
		value, _ := response["service_provider"].(map[string]any)
		return value
	}
	cleanup := func(id string) {
		env.Cleanup("federation service provider "+id, func(ctx context.Context) error {
			_, err := identity.Delete(ctx, root+"/"+url.PathEscape(id), nil)
			return err
		})
	}
	projection := func(id, authURL, assertionURL string) map[string]any {
		return map[string]any{"id": id, "auth_url": authURL, "sp_url": assertionURL}
	}
	observeToken := func(expected ...map[string]any) {
		t.Helper()
		// Keep the same previously issued token. Ignore unrelated service
		// providers that can exist on a reference cloud.
		env.Quietly(func() {
			var body struct {
				ServiceProviders []map[string]any `json:"service_providers"`
			}
			require.NoError(t, tokens.Get(ctx, member, member.Token()).ExtractInto(&body))
			var owned []map[string]any
			for _, entry := range body.ServiceProviders {
				if entry["id"] == firstID || entry["id"] == secondID {
					owned = append(owned, entry)
				}
			}
			assert.ElementsMatch(t, expected, owned)
		})
	}

	observeToken()
	first := provider(identity, http.MethodPut, firstID, map[string]any{
		"auth_url": firstAuth, "sp_url": firstAssertion,
	}, http.StatusCreated)
	cleanup(firstID)
	assert.Equal(t, firstID, first["id"])
	assert.Equal(t, false, first["enabled"])
	assert.Contains(t, first, "description")
	assert.Nil(t, first["description"])
	assert.Equal(t, "ss:mem:", first["relay_state_prefix"])
	assert.Equal(t, map[string]any{"self": root + "/" + firstID}, first["links"])
	assert.Equal(t, first, provider(identity, http.MethodGet, firstID, nil, http.StatusOK))
	provider(identity, http.MethodHead, firstID, nil, http.StatusOK)
	observeToken()

	second := provider(identity, http.MethodPut, secondID, map[string]any{
		"auth_url": secondAuth, "sp_url": secondAssertion, "enabled": true,
		"description": "second stored provider", "relay_state_prefix": "conformance:",
	}, http.StatusCreated)
	cleanup(secondID)
	assert.Equal(t, true, second["enabled"])
	assert.Equal(t, "conformance:", second["relay_state_prefix"])
	observeToken(projection(secondID, secondAuth, secondAssertion))

	query := root + "?id=" + url.QueryEscape(firstID) + "&enabled=false"
	collection := request(identity, http.MethodGet, query, nil, http.StatusOK)
	assert.Equal(t, []any{first}, collection["service_providers"])
	assert.Equal(t, map[string]any{"self": query, "next": nil, "previous": nil}, collection["links"])
	request(identity, http.MethodHead, query, nil, http.StatusOK)
	for _, id := range []string{firstID, secondID} {
		listed := request(identity, http.MethodGet, root+"?id="+url.QueryEscape(id), nil, http.StatusOK)
		require.Len(t, listed["service_providers"], 1)
		assert.Equal(t, id, listed["service_providers"].([]any)[0].(map[string]any)["id"])
	}

	firstEnabled := provider(identity, http.MethodPatch, firstID, map[string]any{
		"enabled": true, "description": "enabled after token issuance",
	}, http.StatusOK)
	assert.Equal(t, firstAuth, firstEnabled["auth_url"])
	assert.Equal(t, firstAssertion, firstEnabled["sp_url"])
	assert.Equal(t, first["relay_state_prefix"], firstEnabled["relay_state_prefix"])
	observeToken(projection(firstID, firstAuth, firstAssertion), projection(secondID, secondAuth, secondAssertion))

	secondAuth = "https://conformance.example.test/second-updated/v3"
	secondAssertion = "https://conformance.example.test/second-updated/assertion"
	secondUpdated := provider(identity, http.MethodPatch, secondID, map[string]any{
		"auth_url": secondAuth, "sp_url": secondAssertion, "description": nil,
	}, http.StatusOK)
	assert.Equal(t, true, secondUpdated["enabled"])
	assert.Nil(t, secondUpdated["description"])
	assert.Equal(t, "conformance:", secondUpdated["relay_state_prefix"])
	assert.Equal(t, secondUpdated, provider(identity, http.MethodGet, secondID, nil, http.StatusOK))
	observeToken(projection(firstID, firstAuth, firstAssertion), projection(secondID, secondAuth, secondAssertion))

	provider(member, http.MethodGet, firstID, nil, http.StatusForbidden)
	request(member, http.MethodGet, root+"?id="+url.QueryEscape(firstID), nil, http.StatusForbidden)
	provider(member, http.MethodPut, env.Name("member-sp"), map[string]any{
		"auth_url": firstAuth, "sp_url": firstAssertion,
	}, http.StatusForbidden)
	provider(member, http.MethodPatch, firstID, map[string]any{"enabled": false}, http.StatusForbidden)
	provider(member, http.MethodDelete, firstID, nil, http.StatusForbidden)

	firstDisabled := provider(identity, http.MethodPatch, firstID, map[string]any{"enabled": false}, http.StatusOK)
	assert.Equal(t, firstAuth, firstDisabled["auth_url"])
	assert.Equal(t, firstAssertion, firstDisabled["sp_url"])
	assert.Equal(t, "enabled after token issuance", firstDisabled["description"])
	observeToken(projection(secondID, secondAuth, secondAssertion))
	for _, id := range []string{secondID, firstID} {
		provider(identity, http.MethodDelete, id, nil, http.StatusNoContent)
		provider(identity, http.MethodGet, id, nil, http.StatusNotFound)
		provider(identity, http.MethodDelete, id, nil, http.StatusNotFound)
		observeToken()
	}
}
