package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// api/os_oauth1.py ConsumerResource and oauth1/backends/sql.py Consumer.
func TestIdentityConsumersWireExtrasValidationAndSecrets(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const collection = "/OS-OAUTH1/consumers"
	decode := func(body []byte) map[string]any {
		t.Helper()
		var result struct {
			Consumer map[string]any `json:"consumer"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		require.NotNil(t, result.Consumer)
		return result.Consumer
	}
	status, headers, body := request(t, instance, http.MethodPost, identityPath+collection,
		`{"consumer":{"id":"caller-id","secret":"caller-secret","description":null,"label":"%2F+literal","nested":{"enabled":false},"extra":{"discard":"value"}}}`,
		map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	created := decode(body)
	id, ok := created["id"].(string)
	require.True(t, ok)
	require.Regexp(t, `^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, id)
	secret, ok := created["secret"].(string)
	require.True(t, ok)
	require.Regexp(t, `^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, secret)
	assert.NotEqual(t, id, secret)
	path := collection + "/" + id
	want := map[string]any{
		"id": id, "description": nil, "label": "%2F+literal", "nested": map[string]any{"enabled": false},
		"links": map[string]any{"self": instance.URL + identityPath + path},
	}
	delete(created, "secret")
	assert.Equal(t, want, created)
	read := func() {
		t.Helper()
		status, body := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Equal(t, want, decode(body))
		assert.NotContains(t, string(body), secret)
	}
	read()
	for _, description := range []string{fmt.Sprintf("%q", strings.Repeat("한", 65)), "42"} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPost, collection,
			`{"consumer":{"description":`+description+`}}`)
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		read()
	}
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, path,
		`{"consumer":{"description":"`+strings.Repeat("한", 64)+`","label":"changed+%2F","new_field":[1,null],"extra":{"ignored":true}}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	want["description"], want["label"] = strings.Repeat("한", 64), "changed+%2F"
	want["new_field"] = []any{float64(1), nil}
	assert.Equal(t, want, decode(body))
	read()
	for _, payload := range []string{
		`{"consumer":{"description":"` + strings.Repeat("한", 65) + `"}}`,
		`{"consumer":{"description":42}}`, `{"consumer":{"secret":null}}`,
		`{"consumer":{"secret":"replacement"}}`, `{"consumer":{}}`, `{"consumer":{"id":"different"}}`,
	} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPatch, path, payload)
		require.Equal(t, http.StatusBadRequest, status, "payload %s: %s", payload, body)
		read()
	}
	// Validation and ID consistency precede lookup; an allowed null ID is not a rename.
	for _, payload := range []string{`{"consumer":{"secret":null}}`, `{"consumer":{}}`, `{"consumer":{"id":"different"}}`} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPatch, collection+"/missing", payload)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	for _, value := range []string{`null`, fmt.Sprintf("%q", id)} {
		status, body := keystoneRequest(t, instance, admin, http.MethodPatch, path, `{"consumer":{"id":`+value+`}}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Equal(t, want, decode(body))
	}
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, path, `{"consumer":{"description":null}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	want["description"] = nil
	assert.Equal(t, want, decode(body))
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, collection+"?description=unmatched&limit=0&unknown=ignored", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Consumers []map[string]any `json:"consumers"`
		Links     map[string]any   `json:"links"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, []map[string]any{want}, listed.Consumers)
	assert.Nil(t, listed.Links["next"])
	assert.Nil(t, listed.Links["previous"])
	status, body = keystoneRequest(t, instance, admin, http.MethodHead, path, "")
	assert.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)
	status, body = keystoneRequest(t, instance, admin, http.MethodDelete, path, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		status, body := keystoneRequest(t, instance, admin, method, path, "")
		require.Equal(t, http.StatusNotFound, status, "%s", body)
	}
}

func TestIdentityConsumersPolicyBeforeValidationAndLookup(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const collection = "/OS-OAUTH1/consumers"
	status, body := keystoneRequest(t, instance, admin, http.MethodPost, collection, `{"consumer":{}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Consumer struct {
			ID string `json:"id"`
		} `json:"consumer"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotEmpty(t, created.Consumer.ID)
	reader := createGrantUser(t, instance, admin, "consumer-reader", "default")
	status, body = keystoneRequest(t, instance, admin, http.MethodPut, "/system/users/"+reader+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, systemReader, body := scopedUserToken(t, instance, reader, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	member := authenticate(t, instance).Token()
	for _, test := range []struct{ method, path, payload, action string }{
		{http.MethodGet, collection, "", "identity:list_consumers"},
		{http.MethodGet, collection + "/missing", "", "identity:get_consumer"},
		{http.MethodPost, collection, `{"consumer":{"description":42}}`, "identity:create_consumer"},
		{http.MethodPatch, collection + "/missing", `{"consumer":{"secret":null}}`, "identity:update_consumer"},
		{http.MethodDelete, collection + "/missing", "", "identity:delete_consumer"},
	} {
		status, body := keystoneRequest(t, instance, member, test.method, test.path, test.payload)
		require.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, test.action), string(body))
		if test.method != http.MethodGet {
			status, body = keystoneRequest(t, instance, systemReader, test.method, test.path, test.payload)
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(forbiddenGrantBody, test.action), string(body))
		}
	}
	for _, path := range []string{collection, collection + "/" + created.Consumer.ID} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, body := keystoneRequest(t, instance, systemReader, method, path, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.NotContains(t, string(body), `"secret"`)
		}
	}
	for _, token := range []string{"", "invalid-token"} {
		status, body := keystoneRequest(t, instance, token, http.MethodGet, collection, "")
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	fresh := issueAdminToken(t, instance, "").ID
	status, body = keystoneRequest(t, instance, fresh, http.MethodGet, collection+"/"+created.Consumer.ID, "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func TestIdentityConsumersResponseWrappingAfterStoredMutation(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const collection = "/OS-OAUTH1/consumers"
	status, body := keystoneRequest(t, instance, admin, http.MethodPost, collection,
		`{"consumer":{"description":"response wrapping","links":{"related":"%2F+literal","self":"caller-self"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var result struct {
		Consumer map[string]any `json:"consumer"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	id, ok := result.Consumer["id"].(string)
	require.True(t, ok)
	path := collection + "/" + id
	wantLinks := map[string]any{"related": "%2F+literal", "self": instance.URL + identityPath + path}
	assert.Equal(t, wantLinks, result.Consumer["links"])
	// Native wrap_member overwrites self after persistence. An invalid links extra
	// therefore fails the response without rolling back the accepted update.
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, path,
		`{"consumer":{"links":42,"description":"persisted before response failure"}}`)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, path, "")
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, path, `{"consumer":{"links":{}}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	result.Consumer = nil
	require.NoError(t, json.Unmarshal(body, &result))
	assert.Equal(t, map[string]any{
		"id": id, "description": "persisted before response failure",
		"links": map[string]any{"self": instance.URL + identityPath + path},
	}, result.Consumer)
	require.NotContains(t, result.Consumer, "secret")
	status, body = keystoneRequest(t, instance, admin, http.MethodDelete, path, "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
}
