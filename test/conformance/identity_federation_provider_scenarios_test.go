package conformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityFederationProviders(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	system := env.AdminSystem().Identity()
	ctx := env.Ctx()
	domain := env.AdminDomain("federation-provider")
	root := identity.ServiceURL("OS-FEDERATION", "identity_providers")
	primaryID := env.Name("primary-idp")
	autoID := env.Name("automatic-idp")
	protocolID := env.Name("stored-protocol")
	remoteA := "https://conformance.example.test/" + env.Name("remote-a")
	remoteB := "https://conformance.example.test/" + env.Name("remote-b")
	remoteC := "https://conformance.example.test/" + env.Name("remote-c")

	request := func(client *gophercloud.ServiceClient, method, path string, body any, status int) map[string]any {
		t.Helper()
		var response map[string]any
		opts := &gophercloud.RequestOpts{OkCodes: []int{status}, JSONBody: body}
		if method != http.MethodHead && status >= 200 && status < 300 && status != http.StatusNoContent {
			opts.JSONResponse = &response
		}
		_, err := client.Request(ctx, method, path, opts)
		require.NoError(t, err, "%s federation identity provider resource", method)
		return response
	}
	provider := func(client *gophercloud.ServiceClient, method, id string, body map[string]any, status int) map[string]any {
		t.Helper()
		var wrapped any
		if body != nil {
			wrapped = map[string]any{"identity_provider": body}
		}
		response := request(client, method, root+"/"+url.PathEscape(id), wrapped, status)
		value, _ := response["identity_provider"].(map[string]any)
		return value
	}
	cleanupProvider := func(id string) {
		env.Cleanup("identity provider "+id, func(ctx context.Context) error {
			_, err := identity.Delete(ctx, root+"/"+url.PathEscape(id), nil)
			return err
		})
	}

	var mappings []string
	for _, suffix := range []string{"provider-first", "provider-second"} {
		id := env.Name(suffix)
		_, err := federation.CreateMapping(ctx, identity, id, federation.CreateMappingOpts{
			Rules: []federation.MappingRule{{
				Local:  []federation.RuleLocal{{User: &federation.RuleUser{Name: "{0}"}}},
				Remote: []federation.RuleRemote{{Type: "HTTP_REMOTE_USER"}},
			}},
		}).Extract()
		require.NoError(t, err)
		env.Cleanup("provider mapping "+id, func(ctx context.Context) error {
			return federation.DeleteMapping(ctx, identity, id).ExtractErr()
		})
		mappings = append(mappings, id)
	}

	created := provider(identity, http.MethodPut, primaryID, map[string]any{
		"domain_id": domain.ID, "remote_ids": []string{remoteB, remoteA},
	}, http.StatusCreated)
	cleanupProvider(primaryID)
	assert.Equal(t, primaryID, created["id"])
	assert.Equal(t, domain.ID, created["domain_id"])
	assert.Equal(t, false, created["enabled"])
	assert.Nil(t, created["description"])
	assert.Nil(t, created["authorization_ttl"])
	assert.Equal(t, []any{remoteB, remoteA}, created["remote_ids"])
	assert.Equal(t, map[string]any{"self": root + "/" + primaryID}, created["links"])
	read := provider(identity, http.MethodGet, primaryID, nil, http.StatusOK)
	assert.Equal(t, []any{remoteA, remoteB}, read["remote_ids"])
	provider(identity, http.MethodHead, primaryID, nil, http.StatusOK)
	listing := request(identity, http.MethodGet, root+"?id="+url.QueryEscape(primaryID)+"&enabled=false", nil, http.StatusOK)
	require.Len(t, listing["identity_providers"], 1)
	assert.Equal(t, map[string]any{"self": root + "/" + primaryID, "protocols": root + "/" + primaryID + "/protocols"},
		listing["identity_providers"].([]any)[0].(map[string]any)["links"])
	provider(identity, http.MethodPatch, primaryID,
		map[string]any{"remote_ids": []string{remoteA, remoteA}}, http.StatusBadRequest)

	// A conflicting create cleans up its temporary generated domain.
	provider(identity, http.MethodPut, autoID, map[string]any{"remote_ids": []string{remoteA}}, http.StatusConflict)
	provider(identity, http.MethodGet, autoID, nil, http.StatusNotFound)
	automatic := provider(identity, http.MethodPut, autoID,
		map[string]any{"remote_ids": []string{remoteC}}, http.StatusCreated)
	cleanupProvider(autoID)
	autoDomainID, ok := automatic["domain_id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, autoDomainID)
	env.Alias(autoDomainID, "automatic-provider-domain")
	env.Cleanup("automatic provider domain", func(ctx context.Context) error {
		return removeDomain(ctx, system, autoDomainID)
	})
	autoDomain, err := domains.Get(ctx, system, autoDomainID).Extract()
	require.NoError(t, err)
	assert.Equal(t, autoDomainID, autoDomain.Name)
	assert.True(t, autoDomain.Enabled)
	assert.Equal(t, "Auto generated federated domain for Identity Provider: "+autoID, autoDomain.Description)

	protocolRoot := root + "/" + primaryID + "/protocols"
	protocolPath := protocolRoot + "/" + protocolID
	protocol := request(identity, http.MethodPut, protocolPath, map[string]any{"protocol": map[string]any{
		"mapping_id": mappings[0], "remote_id_attribute": "HTTP_REMOTE_USER",
	}}, http.StatusCreated)["protocol"].(map[string]any)
	assert.NotContains(t, protocol, "remote_id_attribute")
	assert.NotContains(t, protocol, "idp_id")
	assert.Equal(t, map[string]any{
		"self": identity.ServiceURL("protocols", protocolID), "identity_provider": identity.ServiceURL(primaryID),
	}, protocol["links"])
	assert.Equal(t, protocol, request(identity, http.MethodGet, protocolPath, nil, http.StatusOK)["protocol"])
	protocols := request(identity, http.MethodGet, protocolRoot, nil, http.StatusOK)["protocols"].([]any)
	require.Len(t, protocols, 1)
	listedProtocol := protocols[0].(map[string]any)
	assert.Equal(t, primaryID, listedProtocol["idp_id"])
	assert.Equal(t, "HTTP_REMOTE_USER", listedProtocol["remote_id_attribute"])
	request(identity, http.MethodHead, protocolPath, nil, http.StatusOK)
	request(identity, http.MethodPut, protocolPath,
		map[string]any{"protocol": map[string]any{"mapping_id": mappings[0]}}, http.StatusConflict)
	request(identity, http.MethodPatch, protocolPath, map[string]any{"protocol": map[string]any{
		"mapping_id": mappings[1], "remote_id_attribute": "",
	}}, http.StatusOK)
	request(identity, http.MethodPatch, protocolPath,
		map[string]any{"protocol": map[string]any{"remote_id_attribute": "HTTP_OTHER"}}, http.StatusInternalServerError)
	request(identity, http.MethodPatch, protocolPath,
		map[string]any{"protocol": map[string]any{"mapping_id": env.Name("missing-mapping")}}, http.StatusBadRequest)
	emptyProtocols := request(identity, http.MethodGet, root+"/"+env.Name("missing-idp")+"/protocols", nil, http.StatusOK)
	assert.Empty(t, emptyProtocols["protocols"])

	updated := provider(identity, http.MethodPatch, primaryID, map[string]any{
		"enabled": true, "description": "updated stored provider", "authorization_ttl": 19, "remote_ids": nil,
	}, http.StatusOK)
	assert.Equal(t, true, updated["enabled"])
	assert.Equal(t, "updated stored provider", updated["description"])
	assert.Equal(t, json.Number("19"), updated["authorization_ttl"])
	assert.Empty(t, updated["remote_ids"])
	provider(identity, http.MethodPatch, autoID,
		map[string]any{"remote_ids": []string{remoteA, remoteB}}, http.StatusOK)
	provider(identity, http.MethodPatch, primaryID,
		map[string]any{"remote_ids": []string{remoteA}}, http.StatusConflict)
	assert.Empty(t, provider(identity, http.MethodGet, primaryID, nil, http.StatusOK)["remote_ids"])

	provider(member, http.MethodGet, primaryID, nil, http.StatusForbidden)
	request(member, http.MethodGet, root+"?id="+url.QueryEscape(primaryID), nil, http.StatusForbidden)
	provider(member, http.MethodPut, env.Name("member-idp"), map[string]any{"domain_id": domain.ID}, http.StatusForbidden)
	provider(member, http.MethodPatch, primaryID, map[string]any{"enabled": false}, http.StatusForbidden)
	provider(member, http.MethodDelete, primaryID, nil, http.StatusForbidden)
	request(member, http.MethodGet, protocolRoot, nil, http.StatusForbidden)
	request(member, http.MethodGet, protocolPath, nil, http.StatusForbidden)
	request(member, http.MethodPut, protocolRoot+"/member-protocol",
		map[string]any{"protocol": map[string]any{"mapping_id": mappings[0]}}, http.StatusForbidden)
	request(member, http.MethodPatch, protocolPath,
		map[string]any{"protocol": map[string]any{"mapping_id": mappings[0]}}, http.StatusForbidden)
	request(member, http.MethodDelete, protocolPath, nil, http.StatusForbidden)

	// Removing a mapping leaves the stored protocol reference intact.
	require.NoError(t, federation.DeleteMapping(ctx, identity, mappings[1]).ExtractErr())
	readProtocol := request(identity, http.MethodGet, protocolPath, nil, http.StatusOK)["protocol"].(map[string]any)
	assert.Equal(t, mappings[1], readProtocol["mapping_id"])
	request(identity, http.MethodDelete, protocolPath, nil, http.StatusNoContent)
	request(identity, http.MethodGet, protocolPath, nil, http.StatusNotFound)
	request(identity, http.MethodPut, protocolPath,
		map[string]any{"protocol": map[string]any{"mapping_id": mappings[0]}}, http.StatusCreated)

	provider(identity, http.MethodDelete, autoID, nil, http.StatusNoContent)
	_, err = domains.Get(ctx, system, autoDomainID).Extract()
	require.NoError(t, err, "deleting an identity provider retains its generated domain")
	provider(identity, http.MethodPatch, primaryID,
		map[string]any{"remote_ids": []string{remoteA}}, http.StatusOK)
	require.NoError(t, removeDomain(ctx, system, autoDomainID))
	_, err = domains.Get(ctx, system, autoDomainID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, removeDomain(ctx, system, domain.ID))
	provider(identity, http.MethodGet, primaryID, nil, http.StatusNotFound)
	request(identity, http.MethodGet, protocolPath, nil, http.StatusNotFound)
	assert.Empty(t, request(identity, http.MethodGet, protocolRoot, nil, http.StatusOK)["protocols"])
	_, err = federation.GetMapping(ctx, identity, mappings[0]).Extract()
	require.NoError(t, err, "domain deletion leaves independent stored mappings intact")
}
