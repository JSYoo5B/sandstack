package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_properties.py
func TestGlanceMetadefPropertiesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	send := func(method, path, body, token string, want int) string {
		t.Helper()
		status, data := imagePolicySend(t, instance, method, path, body, token, nil)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return string(data)
	}
	namespace := metadefNamespacesPath + "/cpu"
	properties := namespace + "/properties"

	created := send(http.MethodPost, metadefNamespacesPath, `{"namespace":"cpu","visibility":"public",`+
		`"resource_type_associations":[{"name":"flavor","prefix":"hw:"}],`+
		`"properties":{"cores":{"title":"Cores","type":"integer","minimum":1.9,"default":2}}}`,
		admin, http.StatusCreated)

	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(created), &body))
	assert.JSONEq(t, `{"cores":{"title":"Cores","type":"integer","minimum":1,"default":"2"}}`,
		marshalMember(t, body, "properties"))

	added := send(http.MethodPost, properties,
		`{"name":"sockets","title":"Sockets","type":"string","enum":["1","2"]}`, admin, http.StatusCreated)

	assert.JSONEq(t, `{"name":"sockets","title":"Sockets","type":"string","enum":["1","2"]}`, added)
	assert.JSONEq(t, `{"properties":{"cores":{"title":"Cores","type":"integer","minimum":1,"default":"2"},`+
		`"sockets":{"name":"sockets","title":"Sockets","type":"string","enum":["1","2"]}}}`,
		send(http.MethodGet, properties, "", member, http.StatusOK))
	require.NoError(t, json.Unmarshal(
		[]byte(send(http.MethodGet, namespace+"?resource_type=flavor", "", member, http.StatusOK)), &body))
	assert.Contains(t, body["properties"], "hw:cores")
	assert.JSONEq(t, `{"name":"cores","title":"Cores","type":"integer","minimum":1,"default":"2"}`,
		send(http.MethodGet, properties+"/hw:cores?resource_type=flavor", "", member, http.StatusOK))
	assert.Contains(t, send(http.MethodGet, properties+"/cores?resource_type=flavor", "", member,
		http.StatusNotFound), "Property cores does not start with the expected resource type association "+
		"prefix of 'hw:'.")
	assert.Contains(t, send(http.MethodGet, properties+"/cores?resource_type=other", "", member,
		http.StatusNotFound), "The metadata definition resource-type with name=other, was not found.")

	send(http.MethodPut, properties+"/sockets", `{"name":"threads","title":"Threads","type":"integer"}`,
		admin, http.StatusOK)

	for _, test := range []struct {
		method, path, body, token string
		status                    int
		message                   string
	}{
		{http.MethodGet, properties + "/sockets", "", member, http.StatusNotFound,
			"Could not find property sockets"},
		{http.MethodPost, properties, `{"name":"cores","title":"t","type":"string"}`, admin, http.StatusConflict,
			"A metadata definition property with name=cores already exists in namespace=cpu."},
		{http.MethodPut, properties + "/threads", `{"name":"cores","title":"t","type":"string"}`, admin,
			http.StatusConflict, "Invalid update. It would result in a duplicate metadata definition property " +
				"with the same name=cores in namespace=cpu."},
		{http.MethodPost, properties, `{"name":"x","title":"t","type":"string"}`, member, http.StatusForbidden,
			"You are not authorized to complete add_metadef_property action."},
		{http.MethodPost, properties, `{"name":"x","title":"😀","type":"string"}`, admin, http.StatusBadRequest,
			"Couldn't create metadata property: Title can't contain 4 byte unicode characters."},
		{http.MethodPost, properties, `{"name":"x","title":"t","type":"string","default":"é"}`, admin,
			http.StatusBadRequest, "Error decoding your request. Either the URL or the request body " +
				"contained characters that could not be decoded by Glance"},
	} {
		assert.Contains(t, send(test.method, test.path, test.body, test.token, test.status), test.message)
	}
	send(http.MethodPost, properties, `{"name":"x","title":"t","type":"string","required":["a"]}`, admin,
		http.StatusInternalServerError)

	send(http.MethodDelete, properties+"/threads", "", admin, http.StatusNoContent)
	send(http.MethodDelete, properties, "", admin, http.StatusNoContent)

	assert.JSONEq(t, `{"properties":{}}`, send(http.MethodGet, properties, "", member, http.StatusOK))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_namespaces.py
func TestGlanceMetadefNestedPropertyFailuresWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	auth := map[string]string{"X-Auth-Token": admin, "Accept": "application/json"}
	send := func(method, path, body string) (int, string) {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, auth)
		if status == http.StatusOK {
			return status, string(data)
		}
		var refusal struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &refusal), "%s", data)
		return status, refusal.Message
	}

	status, message := send(http.MethodPost, metadefNamespacesPath,
		`{"namespace":"n","properties":{"p":{"title":"t","type":"string","minLength":-1}}}`)

	require.Equal(t, http.StatusBadRequest, status, message)
	assert.Contains(t, message, "-1 is less than the minimum of 0\n\nFailed validating 'minimum' in schema"+
		"['properties']['properties']['additionalProperties']['properties']['minLength']['allOf'][0]:\n"+
		"    {'minimum': 0, 'type': 'integer'}\n\nOn instance['properties']['p']['minLength']:\n    -1")

	status, message = send(http.MethodPost, "/image/v2/metadefs/namespaces/n/properties",
		`{"name":"p","type":"string"}`)

	require.Equal(t, http.StatusBadRequest, status, message)
	assert.Contains(t, message, "'title' is a required property\n\nFailed validating 'required' in schema:")

	status, _ = send(http.MethodPost, metadefNamespacesPath, `{"namespace":"half","properties":{`+
		`"a":{"title":"t","type":"string"},"b":{"title":"😀","type":"string"}}}`)

	require.Equal(t, http.StatusBadRequest, status)
	status, listed := send(http.MethodGet, metadefNamespacesPath+"/half/properties", "")
	require.Equal(t, http.StatusOK, status, listed)
	assert.JSONEq(t, `{"properties":{"a":{"title":"t","type":"string"}}}`, listed)
}

// https://opendev.org/openstack/wsme/src/commit/bc10cb9be689794a6c3a73cf6885f014b4497de8/wsme/rest/json.py
func TestGlanceMetadefNestedBooleanCoercionWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	status, data := imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath, `{"namespace":"n",`+
		`"properties":{"a":{"title":"t","type":"string","confidential":"yes"},`+
		`"b":{"title":"t","type":"string","confidential":0}}}`, admin, nil)

	require.Equal(t, http.StatusCreated, status, "%s", data)
	var body map[string]any
	require.NoError(t, json.Unmarshal(data, &body))
	assert.JSONEq(t, `{"a":{"title":"t","type":"string","confidential":true},`+
		`"b":{"title":"t","type":"string","confidential":false}}`, marshalMember(t, body, "properties"))

	status, data = imagePolicySend(t, instance, http.MethodPost, metadefNamespacesPath,
		`{"namespace":"m","properties":{"a":{"title":"t","type":"string","confidential":1.0}}}`, admin, nil)

	assert.Equal(t, http.StatusInternalServerError, status, "%s", data)
}

func marshalMember(t *testing.T, body map[string]any, member string) string {
	t.Helper()
	data, err := json.Marshal(body[member])
	require.NoError(t, err)
	return string(data)
}
