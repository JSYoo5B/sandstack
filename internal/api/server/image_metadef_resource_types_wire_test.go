package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const metadefResourceTypesPath = "/image/v2/metadefs/resource_types"

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_resource_types.py
func TestGlanceMetadefResourceTypeAssociationsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	foreign := authenticateSecond(t, instance).Token()
	send := func(method, path, body, token string, want int) map[string]any {
		t.Helper()
		status, data := imagePolicySend(t, instance, method, path, body, token, nil)
		require.Equal(t, want, status, "%s", data)
		var decoded map[string]any
		if want != http.StatusNoContent {
			require.NoError(t, json.Unmarshal(data, &decoded))
		}
		return decoded
	}
	names := func(body map[string]any, member, key string) []string {
		t.Helper()
		found := []string{}
		items, ok := body[member].([]any)
		require.True(t, ok, "%v", body)
		for _, item := range items {
			found = append(found, item.(map[string]any)[key].(string))
		}
		return found
	}
	collection := metadefNamespacesPath + "/compute/resource_types"

	assert.Empty(t, send(http.MethodGet, metadefResourceTypesPath, "", member, http.StatusOK)["resource_types"])

	created := send(http.MethodPost, metadefNamespacesPath, `{"namespace":"compute","visibility":"public",`+
		`"resource_type_associations":`+
		`[{"name":"OS::Glance::Image","prefix":"hw_"}]}`, admin, http.StatusCreated)

	assert.Equal(t, []any{map[string]any{"name": "OS::Glance::Image", "prefix": "hw_"}},
		created["resource_type_associations"])
	added := send(http.MethodPost, collection,
		`{"name":"OS::Nova::Server","properties_target":"image"}`, admin, http.StatusCreated)
	assert.Equal(t, "image", added["properties_target"])
	assert.NotContains(t, added, "prefix")
	assert.Contains(t, added, "created_at")

	listed := send(http.MethodGet, collection, "", member, http.StatusOK)
	assert.Equal(t, []string{"OS::Glance::Image", "OS::Nova::Server"},
		names(listed, "resource_type_associations", "name"))
	shown := send(http.MethodGet, metadefNamespacesPath+"/compute?resource_type=OS::Glance::Image", "", member,
		http.StatusOK)
	assert.Len(t, shown["resource_type_associations"], 2)

	filtered := metadefNamespacesPath + "?resource_types=OS::Cinder::Volume,OS::Nova::Server"
	assert.Equal(t, []string{"compute"},
		names(send(http.MethodGet, filtered, "", member, http.StatusOK), "namespaces", "namespace"))

	replaced := send(http.MethodPut, metadefNamespacesPath+"/compute",
		`{"namespace":"compute","visibility":"public"}`, admin, http.StatusOK)
	assert.NotContains(t, replaced, "resource_type_associations")
	kept := send(http.MethodGet, metadefNamespacesPath+"/compute", "", member, http.StatusOK)
	assert.Len(t, kept["resource_type_associations"], 2)

	send(http.MethodDelete, collection+"/OS::Nova::Server", "", admin, http.StatusNoContent)
	assert.Empty(t, names(send(http.MethodGet, filtered, "", member, http.StatusOK), "namespaces", "namespace"))
	send(http.MethodDelete, metadefNamespacesPath+"/compute", "", admin, http.StatusNoContent)
	types := send(http.MethodGet, metadefResourceTypesPath, "", foreign, http.StatusOK)
	assert.Equal(t, []string{"OS::Glance::Image", "OS::Nova::Server"}, names(types, "resource_types", "name"))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_resource_types.py
func TestGlanceMetadefResourceTypeRefusalsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	foreign := authenticateSecond(t, instance).Token()
	for _, body := range []string{
		`{"namespace":"hidden"}`,
		`{"namespace":"locked","visibility":"public","protected":true,"resource_type_associations":[{"name":"a"}]}`,
	} {
		status, data := imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath, body, admin, nil)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	hidden := metadefNamespacesPath + "/hidden/resource_types"
	locked := metadefNamespacesPath + "/locked/resource_types"

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		message                         string
	}{
		{"add by member", http.MethodPost, locked, `{"name":"b"}`, member, http.StatusForbidden,
			"You are not authorized to complete add_metadef_resource_type_association action."},
		{"remove by member", http.MethodDelete, locked + "/a", "", member, http.StatusForbidden,
			"You are not authorized to complete remove_metadef_resource_type_association action."},
		{"list hidden", http.MethodGet, hidden, "", foreign, http.StatusNotFound, "Namespace hidden not found"},
		{"duplicate", http.MethodPost, locked, `{"name":"a"}`, admin, http.StatusConflict,
			"The metadata definition resource-type association of resource-type=a to namespace=locked already exists."},
		{"protected", http.MethodDelete, locked + "/a", "", admin, http.StatusForbidden,
			"Metadata definition resource-type-association a is protected and cannot be deleted."},
		{"missing", http.MethodDelete, locked + "/b", "", admin, http.StatusNotFound,
			"Failed to find resource type b to delete"},
		{"read-only", http.MethodPost, locked, `{"name":"b","created_at":"x"}`, admin, http.StatusForbidden,
			"Attribute 'created_at' is read-only."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := imagePolicySend(t, instance, test.method, test.path, test.body, test.token, nil)

			assert.Equal(t, test.status, status, "%s", data)
			assert.Equal(t, test.message, glanceErrorMessage(t, data))
		})
	}

	auth := map[string]string{"X-Auth-Token": admin, "Accept": "application/json"}
	for _, test := range []struct{ path, body, message string }{
		{hidden, `{}`, "'name' is a required property"},
		{metadefNamespacesPath, `{"namespace":"x","resource_type_associations":[{"name":1}]}`,
			"On instance['resource_type_associations'][0]['name']:\n    1"},
		{metadefNamespacesPath, `{"namespace":"x","resource_type_associations":["a"]}`,
			"'a' is not of type 'object'"},
	} {
		status, _, data := request(t, instance, http.MethodPost, test.path, test.body, auth)
		require.Equal(t, http.StatusBadRequest, status, "%s", data)
		var refusal struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &refusal))
		assert.Contains(t, refusal.Message, test.message)
	}

	for _, item := range []string{`{"name":"a","extra":1}`, `{"prefix":"p"}`, `{"name":"a","created_at":1}`} {
		status, data := imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath,
			`{"namespace":"unmodelled","resource_type_associations":[`+item+`]}`, admin, nil)

		assert.Equal(t, http.StatusInternalServerError, status, "%s: %s", item, data)
	}

	for _, protected := range []bool{false, true} {
		name := map[bool]string{false: "dropped", true: "kept"}[protected]
		body, err := json.Marshal(map[string]any{"namespace": name, "protected": protected,
			"resource_type_associations": []map[string]string{{"name": "a"}, {"name": "a"}}})
		require.NoError(t, err)

		status, data := imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath, string(body), admin, nil)

		require.Equal(t, http.StatusConflict, status, "%s", data)
		status, data = imagePolicySend(t, instance, http.MethodGet, metadefNamespacesPath+"/"+name, "", admin, nil)
		want := map[bool]int{false: http.StatusNotFound, true: http.StatusOK}[protected]
		assert.Equal(t, want, status, "%s", data)
	}
}
