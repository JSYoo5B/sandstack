package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/object.py
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/property.py
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/tag.py
func TestImageMetadefContentRenameWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	namespace := metadefNamespacesPath + "/rename"
	send := func(method, path, body string) (int, []byte) {
		t.Helper()
		return imagePolicySend(t, instance, method, path, body, admin, nil)
	}
	status, data := send(http.MethodPost, metadefNamespacesPath, `{"namespace":"rename",`+
		`"objects":[{"name":"a"},{"name":"b"}],"tags":[{"name":"a"},{"name":"b"}],`+
		`"properties":{"a":{"type":"string","title":"A"},"b":{"type":"string","title":"B"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	for _, test := range []struct {
		path, body string
		status     int
		message    string
	}{
		{namespace + "/objects/a", `{"name":"b"}`, http.StatusConflict,
			"Invalid update. It would result in a duplicate metadata definition object with the same name=b " +
				"in namespace=rename."},
		{namespace + "/properties/a", `{"name":"b","type":"string","title":"A"}`, http.StatusConflict,
			"Invalid update. It would result in a duplicate metadata definition property with the same name=b " +
				"in namespace=rename."},
		{namespace + "/tags/a", `{"name":"b"}`, http.StatusConflict,
			"A metadata tag with name=b already exists in namespace=rename. " +
				"(Please note that metadata tag names are case insensitive)."},
		{namespace + "/objects/absent", `{"name":"c"}`, http.StatusNotFound,
			"Could not find metadata object absent"},
		{namespace + "/properties/absent", `{"name":"c","type":"string","title":"C"}`, http.StatusNotFound,
			"Could not find property absent"},
		{namespace + "/tags/absent", `{"name":"c"}`, http.StatusNotFound, "Could not find metadata tag absent"},
	} {
		status, data := send(http.MethodPut, test.path, test.body)

		require.Equal(t, test.status, status, "%s: %s", test.path, data)
		assert.Equal(t, test.message, glanceErrorMessage(t, data), test.path)
	}

	for _, path := range []string{namespace + "/objects/a", namespace + "/tags/a"} {
		status, data := send(http.MethodPut, path, `{"name":"c"}`)
		require.Equal(t, http.StatusOK, status, "%s", data)
	}
	status, data = send(http.MethodPut, namespace+"/properties/a", `{"name":"c","type":"string","title":"A"}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	status, data = send(http.MethodGet, namespace, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var renamed struct {
		Objects []struct {
			Name string `json:"name"`
		} `json:"objects"`
		Tags []struct {
			Name string `json:"name"`
		} `json:"tags"`
		Properties map[string]any `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(data, &renamed))
	var objects, tags []string
	for _, object := range renamed.Objects {
		objects = append(objects, object.Name)
	}
	for _, tag := range renamed.Tags {
		tags = append(tags, tag.Name)
	}
	assert.ElementsMatch(t, []string{"b", "c"}, objects)
	assert.ElementsMatch(t, []string{"b", "c"}, tags)
	assert.Len(t, renamed.Properties, 2)
	assert.Contains(t, renamed.Properties, "c")
}
