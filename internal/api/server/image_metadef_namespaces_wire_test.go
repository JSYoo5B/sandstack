package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const metadefNamespacesPath = "/image/v2/metadefs/namespaces"

type metadefNamespaceList struct {
	Namespaces []map[string]any `json:"namespaces"`
	First      string           `json:"first"`
	Next       string           `json:"next"`
	Schema     string           `json:"schema"`
}

func (l metadefNamespaceList) names() []string {
	names := []string{}
	for _, namespace := range l.Namespaces {
		names = append(names, namespace["namespace"].(string))
	}
	return names
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_namespaces.py
func TestGlanceMetadefNamespaceLifecycleWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	foreign := authenticateSecond(t, instance).Token()
	send := func(method, path, body, token string) (int, []byte) {
		t.Helper()
		return imagePolicySend(t, instance, method, path, body, token, nil)
	}
	list := func(query, token string) metadefNamespaceList {
		t.Helper()
		status, data := send(http.MethodGet, metadefNamespacesPath+query, "", token)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var page metadefNamespaceList
		require.NoError(t, json.Unmarshal(data, &page))
		return page
	}

	empty := list("", member)

	assert.Equal(t, []string{}, empty.names())
	assert.Equal(t, "/v2/metadefs/namespaces", empty.First)
	assert.Equal(t, "/v2/schemas/metadefs/namespaces", empty.Schema)

	status, headers, data := request(t, instance, http.MethodPost, metadefNamespacesPath,
		`{"namespace":"OS::Private","tags":[]}`, map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created map[string]any
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Equal(t, instance.URL+"/v2/metadefs/namespaces/OS::Private", headers.Get("Location"))
	assert.Equal(t, "private", created["visibility"])
	assert.Equal(t, false, created["protected"])
	assert.Equal(t, "/v2/metadefs/namespaces/OS::Private", created["self"])
	assert.Equal(t, "/v2/schemas/metadefs/namespace", created["schema"])
	assert.Equal(t, []any{}, created["tags"])
	assert.NotContains(t, created, "display_name")
	assert.NotContains(t, created, "objects")

	for _, body := range []string{
		`{"namespace":"OS::Public","visibility":"public","protected":true,"display_name":"Public"}`,
		`{"namespace":"OS::Shared","visibility":"public","description":"second"}`,
	} {
		status, data = send(http.MethodPost, metadefNamespacesPath, body, admin)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}

	assert.Equal(t, []string{"OS::Public", "OS::Shared"}, list("?sort_key=namespace&sort_dir=asc", foreign).names())
	first := list("?sort_key=namespace&sort_dir=asc&limit=2", admin)
	assert.Equal(t, []string{"OS::Private", "OS::Public"}, first.names())
	assert.Equal(t, "/v2/metadefs/namespaces?sort_key=namespace&sort_dir=asc&limit=2", first.First)
	assert.Equal(t,
		"/v2/metadefs/namespaces?sort_key=namespace&sort_dir=asc&limit=2&marker=OS%3A%3APublic", first.Next)
	rest := list("?sort_key=namespace&sort_dir=asc&limit=2&marker=OS::Public", admin)
	assert.Equal(t, []string{"OS::Shared"}, rest.names())
	assert.Empty(t, rest.Next)
	assert.Equal(t, []string{"OS::Private"}, list("?visibility=private", admin).names())
	assert.Equal(t, []string{}, list("?resource_types=OS::Nova::Server", admin).names())

	updated := `{"namespace":"OS::Renamed","visibility":"public"}`
	status, data = send(http.MethodPut, metadefNamespacesPath+"/OS::Private", updated, admin)
	require.Equal(t, http.StatusOK, status, "%s", data)
	status, data = send(http.MethodGet, metadefNamespacesPath+"/OS::Renamed", "", foreign)
	require.Equal(t, http.StatusOK, status, "%s", data)

	status, data = send(http.MethodDelete, metadefNamespacesPath+"/OS::Renamed", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	assert.Equal(t, []string{"OS::Public", "OS::Shared"}, list("?sort_key=namespace&sort_dir=asc", admin).names())
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py
func TestGlanceMetadefNamespaceRefusalsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	foreign := authenticateSecond(t, instance).Token()
	for _, body := range []string{
		`{"namespace":"hidden"}`,
		`{"namespace":"locked","visibility":"public","protected":true}`,
	} {
		status, data := imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath, body, admin, nil)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	hidden, locked := metadefNamespacesPath+"/hidden", metadefNamespacesPath+"/locked"
	notFound := "The resource could not be found."

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		message                         string
	}{
		{"create by member", http.MethodPost, metadefNamespacesPath, `{"namespace":"x"}`, member,
			http.StatusForbidden, "You are not authorized to complete add_metadef_namespace action."},
		{"update by member", http.MethodPut, locked, `{"namespace":"locked"}`, member,
			http.StatusForbidden, "You are not authorized to complete modify_metadef_namespace action."},
		{"delete by member", http.MethodDelete, locked, "", member,
			http.StatusForbidden, "You are not authorized to complete delete_metadef_namespace action."},
		{"show hidden", http.MethodGet, hidden, "", foreign, http.StatusNotFound, notFound},
		{"update hidden", http.MethodPut, hidden, `{"namespace":"hidden"}`, foreign,
			http.StatusNotFound, "Namespace hidden not found"},
		{"delete hidden", http.MethodDelete, hidden, "", foreign, http.StatusNotFound, "Namespace hidden not found"},
		{"show missing", http.MethodGet, metadefNamespacesPath + "/gone", "", admin,
			http.StatusNotFound, "Metadata definition namespace=gone was not found."},
		{"hidden marker", http.MethodGet, metadefNamespacesPath + "?marker=hidden", "", foreign,
			http.StatusForbidden, "Forbidding request, metadata definition namespace=hidden is not visible."},
		{"duplicate create", http.MethodPost, metadefNamespacesPath, `{"namespace":"hidden"}`, admin,
			http.StatusConflict, "The metadata definition namespace=hidden already exists."},
		{"duplicate rename", http.MethodPut, hidden, `{"namespace":"locked"}`, admin,
			http.StatusConflict, "Invalid update. It would result in a duplicate metadata definition " +
				"namespace with the same name of locked"},
		{"delete protected", http.MethodDelete, locked, "", admin,
			http.StatusForbidden, "Metadata definition namespace locked is protected and cannot be deleted."},
		{"read-only attribute", http.MethodPost, metadefNamespacesPath, `{"self":"x"}`, admin,
			http.StatusForbidden, "Attribute 'self' is read-only."},
		{"no body", http.MethodPost, metadefNamespacesPath, "", admin,
			http.StatusBadRequest, "Body expected in request."},
		{"four byte text", http.MethodPost, metadefNamespacesPath, `{"namespace":"x","display_name":"😀"}`, admin,
			http.StatusBadRequest,
			"Couldn't create metadata namespace: Display_Name can't contain 4 byte unicode characters."},
		{"limit", http.MethodGet, metadefNamespacesPath + "?limit=-1", "", admin,
			http.StatusBadRequest, "limit param must be positive"},
		{"sort direction", http.MethodGet, metadefNamespacesPath + "?sort_dir=up", "", admin,
			http.StatusBadRequest, "Invalid sort direction: up"},
		{"visibility", http.MethodGet, metadefNamespacesPath + "?visibility=shared", "", admin,
			http.StatusBadRequest, "Invalid visibility value: shared"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := imagePolicySend(t, instance, test.method, test.path, test.body, test.token, nil)

			assert.Equal(t, test.status, status, "%s", data)
			assert.Equal(t, test.message, glanceErrorMessage(t, data))
		})
	}

	for _, query := range []string{"?limit=ten", "?sort_key=size"} {
		status, data := imagePolicySend(t, instance, http.MethodGet, metadefNamespacesPath+query, "", admin, nil)
		assert.Equal(t, http.StatusInternalServerError, status, "%s: %s", query, data)
	}
	status, data := imagePolicySend(t, instance, http.MethodGet, hidden+"?verbose=1", "", admin, nil)
	assert.Equal(t, http.StatusInternalServerError, status, "%s", data)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py
func TestGlanceMetadefNamespaceSchemasWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	auth := map[string]string{"X-Auth-Token": admin, "Accept": "application/json"}
	var schema struct {
		Name       string         `json:"name"`
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}

	status, _, data := request(t, instance, http.MethodGet, "/image/v2/schemas/metadefs/namespace", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", data)
	require.NoError(t, json.Unmarshal(data, &schema))
	assert.Equal(t, "namespace", schema.Name)
	assert.Equal(t, []string{"namespace"}, schema.Required)
	assert.Len(t, schema.Properties, 14)

	status, _, data = request(t, instance, http.MethodGet, "/image/v2/schemas/metadefs/namespaces", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", data)
	require.NoError(t, json.Unmarshal(data, &schema))
	assert.Equal(t, "namespaces", schema.Name)
	assert.Contains(t, schema.Properties, "namespaces")

	status, _, data = request(t, instance, http.MethodPost, metadefNamespacesPath,
		`{"namespace":"x","visibility":"shared"}`, auth)

	require.Equal(t, http.StatusBadRequest, status, "%s", data)
	var refusal struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(data, &refusal))
	assert.Equal(t, "Provided object does not match schema 'namespace': "+
		"'shared' is not one of ['public', 'private']\n\n"+
		"Failed validating 'enum' in schema['properties']['visibility']:\n"+
		"    {'type': 'string',\n"+
		"     'description': 'Scope of namespace accessibility.',\n"+
		"     'enum': ['public', 'private']}\n\n"+
		"On instance['visibility']:\n"+
		"    'shared'<br /><br />\n\n\n", refusal.Message)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L84-L95
func TestGlanceMetadefSchemaErrorsKeepDefinitionOrderWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	refused := func(t *testing.T, path, body string) string {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPost, path, body,
			map[string]string{"X-Auth-Token": admin, "Accept": "application/json"})
		require.Equal(t, http.StatusBadRequest, status, "%s", data)
		var refusal struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &refusal))
		return refusal.Message
	}
	items := "    {'type': 'object',\n" +
		"     'properties': {'name': {'type': 'string'}},\n" +
		"     'required': ['name'],\n" +
		"     'additionalProperties': False}\n\n"

	t.Run("whole schema and instance", func(t *testing.T) {
		message := refused(t, metadefNamespacesPath, `{"visibility":"public","owner":"o"}`)

		assert.Contains(t, message, "Failed validating 'required' in schema:\n"+
			"    {'name': 'namespace',\n"+
			"     'properties': {'namespace': {'type': 'string',\n"+
			"                                  'description': 'The unique namespace '\n")
		assert.Contains(t, message, "On instance:\n    {'visibility': 'public', 'owner': 'o'}")
	})

	t.Run("definitions precede required", func(t *testing.T) {
		message := refused(t, metadefNamespacesPath+"/ns/objects", `{}`)

		properties := strings.Index(message, "{'name': 'object',\n     'properties': {'name': ")
		additional := strings.Index(message, "\n     'additionalProperties': False,\n")
		definitions := strings.Index(message, "\n     'definitions': {'positiveInteger': ")
		required := strings.Index(message, "\n     'required': ['name']}")
		assert.Positive(t, properties, message)
		assert.Greater(t, additional, properties, message)
		assert.Greater(t, definitions, additional, message)
		assert.Greater(t, required, definitions, message)
	})

	t.Run("tag list", func(t *testing.T) {
		message := refused(t, metadefNamespacesPath+"/ns/tags", `{"tags":"x"}`)

		assert.Contains(t, message, "    {'type': 'array',\n"+
			"     'items': {'type': 'object',\n"+
			"               'properties': {'name': {'type': 'string'}},\n"+
			"               'required': ['name'],\n"+
			"               'additionalProperties': False}}\n\n")
	})

	t.Run("first keyword wins", func(t *testing.T) {
		message := refused(t, metadefNamespacesPath+"/ns/tags", `{"tags":[{"z":1,"a":2}]}`)

		assert.Contains(t, message, "'name' is a required property\n\n"+
			"Failed validating 'required' in schema['properties']['tags']['items']:\n"+items+
			"On instance['tags'][0]:\n    {'z': 1, 'a': 2}")
	})
}
