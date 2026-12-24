package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

// Keystone filters on a value whose percent escapes are malformed instead of
// ignoring the parameter.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/tests/unit/test_v3_filters.py#L211-L242
func TestIdentityListsKeepMalformedPercentEscapesInFilters(t *testing.T) {
	handler, err := server.New(testConfig(""))
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	token := issueAdminToken(t, instance, `{"scope":"system"}`).ID

	for _, resource := range []struct{ collection, member string }{
		{"users", "user"}, {"groups", "group"}, {"projects", "project"}, {"roles", "role"}, {"services", "service"},
	} {
		t.Run(resource.collection, func(t *testing.T) {
			attributes := `"name":%q`
			if resource.member == "service" {
				attributes = `"type":"made-up","name":%q`
			} else if resource.member != "role" {
				attributes = `"domain_id":"default","name":%q`
			}
			for _, name := range []string{"%my%name%", "half;name"} {
				status, data := keystoneRequest(t, instance, token, http.MethodPost, "/"+resource.collection,
					fmt.Sprintf(`{%q:{`+attributes+`}}`, resource.member, name))
				require.Equal(t, http.StatusCreated, status, "%s", data)

				listed := listRawIdentityNames(t, instance, token, resource.collection, "name="+name)

				assert.Equal(t, []string{name}, listed)
			}
		})
	}
}

func listRawIdentityNames(t *testing.T, instance *httptest.Server, token, collection, query string) []string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, instance.URL+identityPath+"/"+collection, nil)
	require.NoError(t, err)
	req.URL.RawQuery = query
	req.Header.Set("X-Auth-Token", token)
	response, err := instance.Client().Do(req)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)
	var body map[string]json.RawMessage
	require.NoError(t, json.NewDecoder(response.Body).Decode(&body))
	var items []struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(body[collection], &items))
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}
