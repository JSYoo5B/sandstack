package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_objects.py
func TestGlanceMetadefObjectsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	send := func(method, path, body, token string, want int) string {
		t.Helper()
		status, data := imagePolicySend(t, instance, method, path, body, token, nil)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return string(data)
	}
	decode := func(data string) map[string]any {
		t.Helper()
		var body map[string]any
		require.NoError(t, json.Unmarshal([]byte(data), &body))
		return body
	}
	namespace := metadefNamespacesPath + "/cpu"
	objects := namespace + "/objects"

	created := decode(send(http.MethodPost, metadefNamespacesPath, `{"namespace":"cpu","visibility":"public",`+
		`"resource_type_associations":[{"name":"flavor","prefix":"hw:"}],`+
		`"objects":[{"name":"limits","required":["cores"],`+
		`"properties":{"cores":{"title":"Cores","type":"integer","default":2}}}]}`,
		admin, http.StatusCreated))

	assert.JSONEq(t, `[{"name":"limits","required":["cores"],`+
		`"properties":{"cores":{"title":"Cores","type":"integer","default":"2"}}}]`,
		marshalMember(t, created, "objects"))

	added := decode(send(http.MethodPost, objects, `{"name":"bare"}`, admin, http.StatusCreated))

	assert.Equal(t, "/v2/metadefs/namespaces/cpu/objects/bare", added["self"])
	assert.Equal(t, "/v2/schemas/metadefs/object", added["schema"])
	assert.NotContains(t, added, "required")
	assert.NotContains(t, added, "properties")
	shown := decode(send(http.MethodGet, objects+"/bare", "", member, http.StatusOK))
	assert.Equal(t, []any{}, shown["required"])
	assert.Equal(t, map[string]any{}, shown["properties"])
	listed := decode(send(http.MethodGet, objects+"?limit=1&marker=absent", "", member, http.StatusOK))
	assert.Equal(t, "v2/schemas/metadefs/objects", listed["schema"])
	assert.Len(t, listed["objects"], 2)
	detail := decode(send(http.MethodGet, namespace+"?resource_type=flavor", "", member, http.StatusOK))
	require.Len(t, detail["objects"], 2)
	limits := detail["objects"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{"hw:cores"}, limits["required"])
	assert.Contains(t, limits["properties"], "hw:cores")

	renamed := decode(send(http.MethodPut, objects+"/bare", `{"name":"empty","description":"d"}`, admin,
		http.StatusOK))

	assert.Equal(t, "/v2/metadefs/namespaces/cpu/objects/empty", renamed["self"])

	for _, test := range []struct {
		method, path, body, token string
		status                    int
		message                   string
	}{
		{http.MethodGet, objects + "/bare", "", member, http.StatusNotFound,
			"Could not find metadata object bare"},
		{http.MethodPost, objects, `{"name":"limits"}`, admin, http.StatusConflict,
			"A metadata definition object with name=limits already exists in namespace=cpu."},
		{http.MethodPut, objects + "/empty", `{"name":"limits"}`, admin, http.StatusConflict,
			"Invalid update. It would result in a duplicate metadata definition object with the same " +
				"name=limits in namespace=cpu."},
		{http.MethodPost, objects, `{"name":"x"}`, member, http.StatusForbidden,
			"You are not authorized to complete add_metadef_object action."},
		{http.MethodPost, objects, `{"name":"x","self":"y"}`, admin, http.StatusForbidden,
			"Attribute 'self' is read-only."},
		{http.MethodPost, objects, `{"name":"😀"}`, admin, http.StatusBadRequest,
			"Couldn't create metadata object: Name can't contain 4 byte unicode characters."},
		{http.MethodPost, objects, `{"name":"x","properties":{"p":{"title":"t","type":"string","confidential":true}}}`, admin, http.StatusBadRequest,
			"Provided object does not match schema 'property': Additional properties are not allowed"},
		{http.MethodPost, objects, `{}`, admin, http.StatusBadRequest,
			"Provided object does not match schema 'object': 'name' is a required property"},
		{http.MethodGet, objects + "?limit=0", "", member, http.StatusBadRequest, "limit param must be positive"},
		{http.MethodGet, metadefNamespacesPath + "/none/objects", "", member, http.StatusNotFound,
			"Metadata definition namespace=none was not found."},
		{http.MethodPost, metadefNamespacesPath, `{"namespace":"x","objects":[{"name":"a","extra":1}]}`, admin,
			http.StatusInternalServerError, ""},
		{http.MethodPost, metadefNamespacesPath, `{"namespace":"twice","objects":[{"name":"a"},{"name":"a"}]}`,
			admin, http.StatusConflict, "A metadata definition object with name=a already exists"},
		{http.MethodGet, metadefNamespacesPath + "/twice", "", admin, http.StatusNotFound, "was not found."},
		{http.MethodPost, metadefNamespacesPath, `{"namespace":"kept","objects":[{"name":"a","self":"s"}]}`,
			admin, http.StatusInternalServerError, ""},
		{http.MethodGet, metadefNamespacesPath + "/kept", "", admin, http.StatusOK, `"namespace":"kept"`},
	} {
		assert.Contains(t, send(test.method, test.path, test.body, test.token, test.status), test.message)
	}

	schema := decode(send(http.MethodGet, "/image/v2/schemas/metadefs/object", "", member, http.StatusOK))
	assert.Equal(t, []any{"name"}, schema["required"])
	list := decode(send(http.MethodGet, "/image/v2/schemas/metadefs/objects", "", member, http.StatusOK))
	assert.Contains(t, list["properties"], "objects")

	send(http.MethodDelete, objects+"/empty", "", admin, http.StatusNoContent)
	send(http.MethodDelete, objects, "", admin, http.StatusNoContent)

	assert.Empty(t, decode(send(http.MethodGet, objects, "", member, http.StatusOK))["objects"])
}
