package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityUserFederation(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	ctx := env.Ctx()
	domain := env.AdminDomain("user-federation")
	idpID := env.Name("user-federation-idp")
	mappingID := env.Name("user-federation-mapping")
	protocolA := "first-protocol"
	protocolB := "second-protocol"
	uniqueA := env.Name("first-external-user")
	uniqueB := env.Name("second-external-user")
	replacementUnique := env.Name("replacement-external-user")

	_, err := federation.CreateMapping(ctx, identity, mappingID, federation.CreateMappingOpts{
		Rules: []federation.MappingRule{{
			Local:  []federation.RuleLocal{{User: &federation.RuleUser{Name: "{0}"}}},
			Remote: []federation.RuleRemote{{Type: "HTTP_REMOTE_USER"}},
		}},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("user federation mapping", func(ctx context.Context) error {
		return federation.DeleteMapping(ctx, identity, mappingID).ExtractErr()
	})
	idpURL := identity.ServiceURL("OS-FEDERATION", "identity_providers", idpID)
	_, err = identity.Put(ctx, idpURL, map[string]any{"identity_provider": map[string]any{
		"domain_id": domain.ID,
	}}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
	require.NoError(t, err)
	env.Cleanup("user federation identity provider", func(ctx context.Context) error {
		_, err := identity.Delete(ctx, idpURL, nil)
		return err
	})
	for _, protocol := range []string{protocolA, protocolB} {
		_, err = identity.Put(ctx, identity.ServiceURL("OS-FEDERATION", "identity_providers", idpID, "protocols", protocol),
			map[string]any{"protocol": map[string]any{"mapping_id": mappingID}}, nil,
			&gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
		require.NoError(t, err)
	}
	association := func(idp, protocol, unique string) map[string]any {
		return map[string]any{
			"idp_id": idp, "protocols": []any{map[string]any{"protocol_id": protocol, "unique_id": unique}},
		}
	}
	initial := []any{association(idpID, protocolA, uniqueA), association(idpID, protocolB, uniqueB)}
	initial[0].(map[string]any)["input_only"] = true
	initial[0].(map[string]any)["protocols"].([]any)[0].(map[string]any)["input_only"] = true
	created, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("linked-local-user"), DomainID: domain.ID, Password: grantScenarioPassword,
		Extra: map[string]any{"federated": initial},
	}).Extract()
	require.NoError(t, err)
	env.Alias(created.ID, "linked-local-user")
	env.Cleanup("linked local user", func(ctx context.Context) error {
		return users.Delete(ctx, identity, created.ID).ExtractErr()
	})
	assert.Equal(t, initial, created.Extra["federated"], "creation echoes the supplied association document")
	other, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("other-local-user"), DomainID: domain.ID, Password: grantScenarioPassword,
	}).Extract()
	require.NoError(t, err)
	env.Alias(other.ID, "other-local-user")
	env.Cleanup("other local user", func(ctx context.Context) error {
		return users.Delete(ctx, identity, other.ID).ExtractErr()
	})

	assertAssociations := func(expected ...map[string]any) {
		t.Helper()
		read, err := users.Get(ctx, identity, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, created.Name, read.Name)
		if len(expected) == 0 {
			assert.NotContains(t, read.Extra, "federated")
			return
		}
		groups, ok := read.Extra["federated"].([]any)
		require.True(t, ok)
		require.Len(t, groups, 1)
		group := groups[0].(map[string]any)
		assert.Len(t, group, 2, "GET drops input-only association properties")
		assert.Equal(t, idpID, group["idp_id"])
		protocols := group["protocols"].([]any)
		expectedValues := make([]any, len(expected))
		for i, value := range expected {
			expectedValues[i] = value
		}
		assert.ElementsMatch(t, expectedValues, protocols)
	}
	canonicalA := map[string]any{"protocol_id": protocolA, "unique_id": uniqueA}
	canonicalB := map[string]any{"protocol_id": protocolB, "unique_id": uniqueB}
	assertAssociations(canonicalA, canonicalB)
	list := func(protocol, unique string) []users.User {
		t.Helper()
		pages, err := users.List(identity, users.ListOpts{
			DomainID: domain.ID, IdPID: idpID, ProtocolID: protocol, UniqueID: unique,
		}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := users.ExtractUsers(pages)
		require.NoError(t, err)
		for _, user := range listed {
			assert.NotContains(t, user.Extra, "federated", "user lists omit association documents")
		}
		return listed
	}
	matched := list(protocolA, uniqueA)
	require.Len(t, matched, 1)
	assert.Equal(t, created.ID, matched[0].ID)
	assert.Empty(t, list(protocolA, uniqueB), "all federation filters must match the same association row")

	for _, invalid := range []map[string]any{
		association(env.Name("missing-idp"), protocolA, uniqueA),
		association(idpID, "missing-protocol", uniqueA),
	} {
		_, err = users.Update(ctx, identity, created.ID, users.UpdateOpts{
			Extra: map[string]any{"federated": []any{invalid}},
		}).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	}
	assertAssociations(canonicalA, canonicalB)
	replacement := []any{association(idpID, protocolA, replacementUnique)}
	updatedResult := users.Update(ctx, identity, created.ID, users.UpdateOpts{
		Extra: map[string]any{"federated": replacement},
	})
	_, err = updatedResult.Extract()
	require.NoError(t, err)
	var updatedBody struct {
		User struct {
			Federated []any `json:"federated"`
		} `json:"user"`
	}
	require.NoError(t, updatedResult.ExtractInto(&updatedBody))
	assert.Equal(t, replacement, updatedBody.User.Federated)
	canonicalReplacement := map[string]any{"protocol_id": protocolA, "unique_id": replacementUnique}
	assertAssociations(canonicalReplacement)
	assert.Empty(t, list(protocolA, uniqueA))
	assert.Empty(t, list(protocolB, replacementUnique))
	matched = list(protocolA, replacementUnique)
	require.Len(t, matched, 1)
	assert.Equal(t, created.ID, matched[0].ID)
	_, err = users.Update(ctx, identity, created.ID, users.UpdateOpts{
		Extra: map[string]any{"federated": []any{}},
	}).Extract()
	require.NoError(t, err)
	assertAssociations(canonicalReplacement)
	description := "association-preserving local update"
	_, err = users.Update(ctx, identity, created.ID, users.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	assertAssociations(canonicalReplacement)

	// Use a known second user so a nontransactional association conflict cannot
	// leave an unnamed local account behind on a reference cloud.
	_, err = users.Update(ctx, identity, other.ID, users.UpdateOpts{
		Extra: map[string]any{"federated": replacement},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	otherRead, err := users.Get(ctx, identity, other.ID).Extract()
	require.NoError(t, err)
	assert.NotContains(t, otherRead.Extra, "federated")

	authenticateLocally := func() {
		t.Helper()
		result := tokens.Create(ctx, identity, &tokens.AuthOptions{
			UserID: created.ID, Password: grantScenarioPassword,
		})
		require.NoError(t, result.Err)
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, created.ID, user.ID)
		var body struct {
			Methods []string       `json:"methods"`
			User    map[string]any `json:"user"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.NotContains(t, body.User, "OS-FEDERATION")
		assert.Equal(t, []string{"password"}, body.Methods)
	}
	authenticateLocally()
	_, err = identity.Delete(ctx, idpURL, nil)
	require.NoError(t, err)
	description = "association-removing provider deletion"
	refreshed, err := users.Update(ctx, identity, created.ID, users.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	assert.NotContains(t, refreshed.Extra, "federated")
	assertAssociations()
	authenticateLocally()
	otherRead, err = users.Get(ctx, identity, other.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, other.ID, otherRead.ID)
}
