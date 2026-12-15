package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 validates the first
// query value, ANDs all driver filters, and ignores the SQL marker hint.
func TestIdentityFederationProviderListQueryAndLimitLinks(t *testing.T) {
	instance, admin, domain, _ := federationProviderFixture(t)
	chineseID := strings.Repeat("界", 64)
	ids := []string{"query-first", "query-second", chineseID}
	baseline := make(map[string]json.RawMessage, len(ids))
	for index, id := range ids {
		payload := fmt.Sprintf(`{"identity_provider":{"domain_id":%q,"enabled":%t,"description":%q}}`,
			domain.ID, index < 2, "query%2F+"+id)
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut,
			federationProvidersPath+"/"+url.PathEscape(id), payload)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var result struct {
			Provider map[string]any `json:"identity_provider"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		links := result.Provider["links"].(map[string]any)
		assert.NotContains(t, links, "protocols")
		links["protocols"] = links["self"].(string) + "/protocols"
		listed, err := json.Marshal(result.Provider)
		require.NoError(t, err)
		baseline[id] = listed
	}
	type providerPage struct {
		Providers []json.RawMessage `json:"identity_providers"`
		Links     struct {
			Self     string  `json:"self"`
			Next     *string `json:"next"`
			Previous *string `json:"previous"`
		} `json:"links"`
		Truncated *bool `json:"truncated"`
	}
	load := func(query url.Values) providerPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, identityPath+federationProvidersPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": admin.TokenID})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page providerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Providers)
		assert.NotEmpty(t, page.Links.Self)
		assert.Nil(t, page.Links.Previous)
		return page
	}
	check := func(page providerPage, wantIDs []string, truncated bool) {
		t.Helper()
		require.Len(t, page.Providers, len(wantIDs))
		for index, id := range wantIDs {
			assert.JSONEq(t, string(baseline[id]), string(page.Providers[index]))
		}
		if truncated {
			require.NotNil(t, page.Truncated)
			assert.True(t, *page.Truncated)
		} else {
			assert.Nil(t, page.Truncated)
			assert.Nil(t, page.Links.Next)
		}
	}
	check(load(url.Values{"marker": {"unknown-marker"}}), ids, false)
	check(load(url.Values{"limit": {"3"}}), ids, false)
	check(load(url.Values{"limit": {"", "0"}}), ids, false)
	check(load(url.Values{"enabled": {"true"}, "limit": {"2"}}), ids[:2], false)
	check(load(url.Values{"enabled": {"true", "false"}}), nil, false)
	check(load(url.Values{"enabled": {"false", "true"}}), nil, false)
	// Later values bypass query schema validation but remain ANDed filters;
	// attr_as_boolean treats values outside its false tokens as true.
	check(load(url.Values{"enabled": {"true", "unknown"}}), ids[:2], false)
	check(load(url.Values{"enabled": {"true", ""}}), ids[:2], false)
	check(load(url.Values{"enabled": {"false", ""}}), nil, false)
	check(load(url.Values{"enabled": {"", "false"}}), nil, false)
	check(load(url.Values{"id": {ids[0], ids[1]}}), nil, false)
	check(load(url.Values{"id": {chineseID}}), ids[2:], false)
	check(load(url.Values{"id": {chineseID + "界"}}), nil, false)
	zero := load(url.Values{"limit": {"0"}})
	check(zero, nil, true)
	assert.Nil(t, zero.Links.Next)
	check(load(url.Values{"id": {"absent"}, "limit": {"0"}}), nil, false)
	check(load(url.Values{"limit": {"2", "0"}}), ids[:2], true)

	original := url.Values{
		"limit": {" +٠١ ", "invalid-later"}, "enabled": {"true", "unknown"},
		"marker": {"unknown-marker", "another-marker"}, "opaque": {"first%2F+ space", "discarded"},
	}
	first := load(original)
	check(first, ids[:1], true)
	require.NotNil(t, first.Links.Next)
	next, err := url.Parse(*first.Links.Next)
	require.NoError(t, err)
	assert.Equal(t, instance.URL+identityPath+federationProvidersPath, next.Scheme+"://"+next.Host+next.Path)
	assert.Equal(t, url.Values{"limit": {"1"}, "enabled": {"true"}, "marker": {ids[0]}, "opaque": {"first%2F+ space"}}, next.Query())
	// Native marker hints do not advance this SQL collection. Follow one link
	// explicitly rather than constructing an endlessly repeating pager.
	again := load(next.Query())
	check(again, ids[:1], true)
	require.NotNil(t, again.Links.Next)
	assert.Equal(t, *first.Links.Next, *again.Links.Next)

	member := authenticate(t, instance).Token()
	for _, values := range [][]string{{"unknown", "true"}, {"garbage", "false"}} {
		query := url.Values{"enabled": values}
		for _, token := range []string{admin.TokenID, member} {
			status, body := keystoneRequest(t, instance, token, http.MethodGet,
				federationProvidersPath+"?"+query.Encode(), "")
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
		}
	}
	status, body := keystoneRequest(t, instance, member, http.MethodGet,
		federationProvidersPath+"?enabled=true", "")
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
}
