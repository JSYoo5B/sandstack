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

const federationMappingsPath = "/OS-FEDERATION/mappings"
const wireMappingRules = `[{"local":[{"user":{"name":"{0}%2F+사용자","domain":{}}}],"remote":[{"type":"HTTP_USER"}]}]`

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// api/os_federation.py MappingResource, federation/utils.py schemas1.0–3.0.
func TestIdentityMappingsWireReplacementAndSchemaValidation(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	id := "mapping 한글%2F+ space"
	path := federationMappingsPath + "/" + url.PathEscape(id)
	expected := func(version, rules string) string {
		return fmt.Sprintf(`{"mapping":{"id":%q,"schema_version":%q,"rules":%s,"links":{"self":%q}}}`,
			id, version, rules, instance.URL+identityPath+federationMappingsPath+"/"+id)
	}
	payload := `{"mapping":{"id":"ignored caller ID","extra":"discarded","schema_version":"1.0","rules":` + wireMappingRules + `}}`
	status, headers, body := request(t, instance, http.MethodPut, identityPath+path, payload,
		map[string]string{"X-Auth-Token": admin, "Content-Type": "text/plain"})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, federationWireJSON(t, "error", map[string]any{
		"code": 400, "title": "Bad Request", "message": identityWrongMIMEMessage,
	}), string(body))
	status, headers, body = request(t, instance, http.MethodPut, identityPath+path, payload,
		map[string]string{"X-Auth-Token": admin, "Content-Type": "application/json"})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, expected("1.0", wireMappingRules), string(body))
	read := func(want string) {
		t.Helper()
		status, body := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, want, string(body))
	}
	read(expected("1.0", wireMappingRules))
	status, body = keystoneRequest(t, instance, admin, http.MethodPut, path, payload)
	require.Equal(t, http.StatusConflict, status, "%s", body)
	for _, invalid := range []string{
		`{"mapping":{}}`, `{"mapping":{"rules":[]}}`,
		`{"mapping":{"rules":[{"local":[],"remote":[]}]}}`,
		`{"mapping":{"rules":[{"local":[],"remote":[{"type":"HTTP_USER","regex":true}]}]}}`,
		`{"mapping":{"rules":[{"local":[],"remote":[{"type":"HTTP_USER","any_one_of":[],"not_any_of":[]}]}]}}`,
		`{"mapping":{"rules":[{"local":[{"user":{"name":"x","type":"unknown"}}],"remote":[{"type":"HTTP_USER"}]}]}}`,
		`{"mapping":{"rules":[{"local":[{"group":{"id":"a","name":"b","domain":{}}}],"remote":[{"type":"HTTP_USER"}]}]}}`,
		`{"mapping":{"rules":[{"local":[{"projects_json":"not allowed in1"}],"remote":[{"type":"HTTP_USER"}]}]}}`,
		`{"mapping":{"schema_version":"2.0","rules":[{"local":[{"projects_json":"not allowed in2"}],"remote":[{"type":"HTTP_USER"}]}]}}`,
		`{"mapping":{"schema_version":"3.0","rules":[{"local":[{"projects_json":[]}],"remote":[{"type":"HTTP_USER"}]}]}}`,
	} {
		// Complete schema validation precedes duplicate or missing-target lookup.
		for _, target := range []struct{ method, path string }{{http.MethodPut, path}, {http.MethodPatch, path}, {http.MethodPatch, federationMappingsPath + "/missing"}} {
			status, body := keystoneRequest(t, instance, admin, target.method, target.path, invalid)
			require.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		}
		read(expected("1.0", wireMappingRules))
	}
	replacement := `[{"local":[],"remote":[{"type":"HTTP_GROUPS","whitelist":[42,null],"regex":false}]}]`
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, path, `{"mapping":{"rules":`+replacement+`}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, expected("1.0", replacement), string(body))
	// Local may be empty; remote condition arrays are intentionally untyped.
	read(expected("1.0", replacement))
	for _, suffix := range []string{"", "?limit=0&marker=missing&unknown=ignored"} {
		status, body := keystoneRequest(t, instance, admin, http.MethodGet, federationMappingsPath+suffix, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Mappings []json.RawMessage `json:"mappings"`
			Links    map[string]any    `json:"links"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.Len(t, listed.Mappings, 1)
		var member struct {
			Mapping json.RawMessage `json:"mapping"`
		}
		require.NoError(t, json.Unmarshal([]byte(expected("1.0", replacement)), &member))
		assert.JSONEq(t, string(member.Mapping), string(listed.Mappings[0]))
		assert.Nil(t, listed.Links["next"])
		assert.Nil(t, listed.Links["previous"])
	}
	for _, target := range []string{path, federationMappingsPath} {
		status, body := keystoneRequest(t, instance, admin, http.MethodHead, target, "")
		assert.Equal(t, http.StatusOK, status, "%s", body)
		assert.Empty(t, body)
	}
	status, body = keystoneRequest(t, instance, admin, http.MethodDelete, path, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPatch} {
		status, body := keystoneRequest(t, instance, admin, method, path, payload)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	// The URL ID has only the SQL64-codepoint boundary, not an identifier pattern.
	for _, length := range []int{64, 65} {
		target := federationMappingsPath + "/" + url.PathEscape(strings.Repeat("한", length))
		status, body := keystoneRequest(t, instance, admin, http.MethodPut, target, payload)
		want := http.StatusCreated
		if length == 65 {
			want = http.StatusBadRequest
		}
		require.Equal(t, want, status, "%s", body)
	}
}

func TestIdentityMappingsVersionDefaultsAndPolicyOrdering(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	path := federationMappingsPath + "/version-behavior"
	base := `{"mapping":{"rules":` + wireMappingRules + `}}`
	status, body := keystoneRequest(t, instance, admin, http.MethodPut, path, base)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	for _, value := range []string{`null`, `false`, `0`, `0.0`, `""`, `[]`, `{}`} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPatch, path,
			`{"mapping":{"schema_version":`+value+`,"rules":`+wireMappingRules+`}}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var result struct {
			Mapping struct {
				Version string `json:"schema_version"`
			} `json:"mapping"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, "1.0", result.Mapping.Version)
	}
	member := authenticate(t, instance).Token()
	for _, test := range []struct {
		value  string
		status int
	}{
		{`"4.0"`, http.StatusInternalServerError}, {`1`, http.StatusInternalServerError}, {`true`, http.StatusInternalServerError},
		{`["1.0"]`, http.StatusBadRequest}, {`{"version":"1.0"}`, http.StatusBadRequest},
	} {
		payload := `{"mapping":{"schema_version":` + test.value + `,"rules":` + wireMappingRules + `}}`
		for _, target := range []struct{ method, path string }{{http.MethodPut, path}, {http.MethodPatch, federationMappingsPath + "/missing"}} {
			status, body := keystoneRequest(t, instance, admin, target.method, target.path, payload)
			require.Equal(t, test.status, status, "%s", body)
			status, body = keystoneRequest(t, instance, member, target.method, target.path, payload)
			require.Equal(t, http.StatusForbidden, status, "%s", body)
		}
	}
	reader := createGrantUser(t, instance, admin, "mapping-system-reader", "default")
	status, body = keystoneRequest(t, instance, admin, http.MethodPut, "/system/users/"+reader+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, systemReader, body := scopedUserToken(t, instance, reader, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	for _, target := range []string{path, federationMappingsPath} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, body := keystoneRequest(t, instance, systemReader, method, target, "")
			assert.Equal(t, http.StatusOK, status, "%s", body)
			status, body = keystoneRequest(t, instance, member, method, target, "")
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
		}
	}
	for _, test := range []struct{ method, action string }{{http.MethodPut, "identity:create_mapping"}, {http.MethodPatch, "identity:update_mapping"}, {http.MethodDelete, "identity:delete_mapping"}} {
		status, body := keystoneRequest(t, instance, systemReader, test.method, path, base)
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
	status, body = keystoneRequest(t, instance, fresh, http.MethodGet, path, "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
