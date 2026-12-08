package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/federation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sdkFederationMappingRules(name string) []federation.MappingRule {
	return []federation.MappingRule{{
		Local:  []federation.RuleLocal{{User: &federation.RuleUser{Name: name}}},
		Remote: []federation.RuleRemote{{Type: "HTTP_USER"}},
	}}
}

func TestGophercloudManagesFederationMappings(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	rules := sdkFederationMappingRules("{0}%2F+사용자")
	created, err := federation.CreateMapping(t.Context(), client, "sdk-mapping", federation.CreateMappingOpts{Rules: rules}).Extract()
	require.NoError(t, err)
	want := federation.Mapping{ID: "sdk-mapping", Rules: rules,
		Links: map[string]any{"self": client.ServiceURL("OS-FEDERATION", "mappings", "sdk-mapping")}}
	assert.Equal(t, &want, created)
	read, err := federation.GetMapping(t.Context(), client, want.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, read)
	list := func() []federation.Mapping {
		t.Helper()
		pages, err := federation.ListMappings(client).AllPages(t.Context())
		require.NoError(t, err)
		mappings, err := federation.ExtractMappings(pages)
		require.NoError(t, err)
		return mappings
	}
	assert.Equal(t, []federation.Mapping{want}, list())
	member := &gophercloud.ServiceClient{ProviderClient: authenticate(t, instance), Endpoint: client.Endpoint}
	_, err = federation.GetMapping(t.Context(), member, want.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = federation.CreateMapping(t.Context(), member, "denied", federation.CreateMappingOpts{Rules: rules}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = federation.UpdateMapping(t.Context(), member, want.ID, federation.UpdateMappingOpts{Rules: rules}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.True(t, gophercloud.ResponseCodeIs(federation.DeleteMapping(t.Context(), member, want.ID).ExtractErr(), http.StatusForbidden))
	want.Rules = sdkFederationMappingRules("replacement")
	updated, err := federation.UpdateMapping(t.Context(), client, want.ID, federation.UpdateMappingOpts{Rules: want.Rules}).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, updated)
	assert.Equal(t, []federation.Mapping{want}, list())
	require.NoError(t, federation.DeleteMapping(t.Context(), client, want.ID).ExtractErr())
	_, err = federation.GetMapping(t.Context(), client, want.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, list())
}

type versionedMappingOpts struct {
	Version string
	Rules   []map[string]any
}

func (opts versionedMappingOpts) ToMappingCreateMap() (map[string]any, error) {
	return map[string]any{"mapping": map[string]any{"schema_version": opts.Version, "rules": opts.Rules}}, nil
}
func (opts versionedMappingOpts) ToMappingUpdateMap() (map[string]any, error) {
	return opts.ToMappingCreateMap()
}

type versionedMappingProjection struct {
	ID      string           `json:"id"`
	Version string           `json:"schema_version"`
	Rules   []map[string]any `json:"rules"`
	Links   map[string]any   `json:"links"`
}

// The pinned SDK's built-in model omits schema_version, project domains and
// projects_json. Its documented builders and Result extraction retain them.
func TestGophercloudStoresVersionedFederationMappingSchemas(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	for _, version := range []string{"1.0", "2.0", "3.0"} {
		t.Run(version, func(t *testing.T) {
			id := "sdk-schema-" + version
			local := map[string]any{"user": map[string]any{"name": "{0}%2F+literal"}}
			if version != "1.0" {
				local["projects"] = []any{map[string]any{"name": "unresolved-project", "domain": map[string]any{"name": "unresolved-domain"},
					"roles": []any{map[string]any{"name": "unresolved-role"}}}}
			}
			if version == "3.0" {
				local["projects_json"] = "literal%2F+not parsed as JSON"
			}
			rules := []map[string]any{{"local": []any{local}, "remote": []any{map[string]any{"type": "HTTP_USER"}}}}
			opts := versionedMappingOpts{Version: version, Rules: rules}
			result := federation.CreateMapping(t.Context(), client, id, opts)
			var body struct {
				Mapping versionedMappingProjection `json:"mapping"`
			}
			require.NoError(t, result.ExtractInto(&body))
			want := versionedMappingProjection{ID: id, Version: version, Rules: rules,
				Links: map[string]any{"self": client.ServiceURL("OS-FEDERATION", "mappings", id)}}
			assert.Equal(t, want, body.Mapping)
			require.NoError(t, federation.GetMapping(t.Context(), client, id).ExtractInto(&body))
			assert.Equal(t, want, body.Mapping)
			// PATCH replaces all rules; omitting the version reselects default1.0.
			update := federation.UpdateMapping(t.Context(), client, id, federation.UpdateMappingOpts{Rules: sdkFederationMappingRules("new-user")})
			require.NoError(t, update.ExtractInto(&body))
			assert.Equal(t, "1.0", body.Mapping.Version)
			expected, err := update.Extract()
			require.NoError(t, err)
			assert.Equal(t, sdkFederationMappingRules("new-user"), expected.Rules)
			assert.Len(t, body.Mapping.Rules, 1)
			assert.Equal(t, []any{map[string]any{"user": map[string]any{"name": "new-user"}}}, body.Mapping.Rules[0]["local"])
			require.NoError(t, federation.DeleteMapping(t.Context(), client, id).ExtractErr())
		})
	}
}
