package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The SDK's option extension points carry schema versions and rule fields that
// its built-in structs do not represent.
type mappingScenarioOptions map[string]any

func (opts mappingScenarioOptions) ToMappingCreateMap() (map[string]any, error) {
	return map[string]any{"mapping": map[string]any(opts)}, nil
}

func (opts mappingScenarioOptions) ToMappingUpdateMap() (map[string]any, error) {
	return opts.ToMappingCreateMap()
}

func identityFederationMappings(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()
	baseRules := []federation.MappingRule{{
		Local:  []federation.RuleLocal{{User: &federation.RuleUser{Name: "{0}"}}},
		Remote: []federation.RuleRemote{{Type: "HTTP_REMOTE_USER"}},
	}}
	var ids []string
	var versionThree string

	for _, version := range []string{"1.0", "2.0", "3.0"} {
		id := env.Name("mapping-" + version)
		local := map[string]any{"user": map[string]any{
			"name": "{0}", "domain": map[string]any{"id": "unresolved-mapping-domain"},
		}}
		if version == "2.0" {
			local["projects"] = []any{map[string]any{
				"name": env.Name("mapped-project"), "domain": map[string]any{"name": "unresolved-domain"},
				"roles": []any{map[string]any{"name": "unresolved-mapping-role"}},
			}}
		}
		if version == "3.0" {
			local["projects_json"] = "stored without parsing JSON or executing mapping rules"
			versionThree = id
		}
		rules := []any{map[string]any{
			"local": []any{local}, "remote": []any{map[string]any{"type": "HTTP_REMOTE_USER"}},
		}}
		opts := mappingScenarioOptions{"rules": rules, "schema_version": version}
		result := federation.CreateMapping(ctx, identity, id, opts)
		created, err := result.Extract()
		require.NoError(t, err)
		env.Cleanup("federation mapping "+id, func(ctx context.Context) error {
			return federation.DeleteMapping(ctx, identity, id).ExtractErr()
		})
		assert.Equal(t, id, created.ID)
		assert.Equal(t, identity.ServiceURL("OS-FEDERATION", "mappings", id), created.Links["self"])
		var createdBody struct {
			Mapping map[string]any `json:"mapping"`
		}
		require.NoError(t, result.ExtractInto(&createdBody))
		assert.Equal(t, version, createdBody.Mapping["schema_version"])
		assert.Equal(t, rules, createdBody.Mapping["rules"])
		getResult := federation.GetMapping(ctx, identity, id)
		read, err := getResult.Extract()
		require.NoError(t, err)
		assert.Equal(t, *created, *read)
		var readBody struct {
			Mapping map[string]any `json:"mapping"`
		}
		require.NoError(t, getResult.ExtractInto(&readBody))
		assert.Equal(t, createdBody.Mapping, readBody.Mapping)
		_, err = federation.CreateMapping(ctx, identity, id, opts).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
		ids = append(ids, id)
	}

	// Listing is global and ignores query filters. Keep unrelated reference
	// cloud mappings out of the compared transcript and inspect only owned IDs.
	env.Quietly(func() {
		pages, err := federation.ListMappings(identity).AllPages(ctx)
		require.NoError(t, err)
		var body struct {
			Mappings []map[string]any `json:"mappings"`
		}
		require.NoError(t, pages.(federation.MappingsPage).ExtractInto(&body))
		var found []string
		for _, record := range body.Mappings {
			for _, id := range ids {
				if record["id"] == id {
					found = append(found, id)
				}
			}
		}
		assert.ElementsMatch(t, ids, found)
		var ignored struct {
			Mappings []map[string]any `json:"mappings"`
		}
		_, err = identity.Get(ctx, identity.ServiceURL("OS-FEDERATION", "mappings")+
			"?id=absent&limit=0&marker=absent", &ignored, nil)
		require.NoError(t, err)
		found = nil
		for _, record := range ignored.Mappings {
			for _, id := range ids {
				if record["id"] == id {
					found = append(found, id)
				}
			}
		}
		assert.ElementsMatch(t, ids, found)
	})

	// Omitting a schema version on PATCH selects the default again, and the
	// supplied complete rules replace the previous version-three document.
	updatedResult := federation.UpdateMapping(ctx, identity, versionThree,
		federation.UpdateMappingOpts{Rules: baseRules})
	updated, err := updatedResult.Extract()
	require.NoError(t, err)
	assert.Equal(t, baseRules, updated.Rules)
	var updatedBody struct {
		Mapping map[string]any `json:"mapping"`
	}
	require.NoError(t, updatedResult.ExtractInto(&updatedBody))
	assert.Equal(t, "1.0", updatedBody.Mapping["schema_version"])
	_, err = federation.UpdateMapping(ctx, identity, versionThree, mappingScenarioOptions{
		"schema_version": "1.0", "rules": []any{map[string]any{
			"local":  []any{map[string]any{"projects_json": "not valid in version one"}},
			"remote": []any{map[string]any{"type": "HTTP_REMOTE_USER"}},
		}},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = federation.UpdateMapping(ctx, identity, env.Name("absent-mapping"),
		mappingScenarioOptions{}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = federation.UpdateMapping(ctx, identity, versionThree, mappingScenarioOptions{
		"schema_version": "unsupported", "rules": baseRules,
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusInternalServerError), "%v", err)
	read, err := federation.GetMapping(ctx, identity, versionThree).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseRules, read.Rules, "rejected updates leave the stored rules unchanged")

	_, err = federation.GetMapping(ctx, member, ids[0]).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = federation.ListMappings(member).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = federation.CreateMapping(ctx, member, env.Name("member-mapping"),
		federation.CreateMappingOpts{Rules: baseRules}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = federation.UpdateMapping(ctx, member, ids[0], federation.UpdateMappingOpts{Rules: baseRules}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = federation.DeleteMapping(ctx, member, ids[0]).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	for _, id := range ids {
		require.NoError(t, federation.DeleteMapping(ctx, identity, id).ExtractErr())
		_, err = federation.GetMapping(ctx, identity, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
		err = federation.DeleteMapping(ctx, identity, id).ExtractErr()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}
