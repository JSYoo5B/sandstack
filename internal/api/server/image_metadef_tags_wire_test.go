package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_tags.py
func TestGlanceMetadefTagsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	send := func(method, path, body, token string, want int, headers map[string]string) string {
		t.Helper()
		status, data := imagePolicySend(t, instance, method, path, body, token, headers)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return string(data)
	}
	namespace := metadefNamespacesPath + "/cpu"
	tags := namespace + "/tags"

	created := send(http.MethodPost, metadefNamespacesPath,
		`{"namespace":"cpu","visibility":"public","tags":[{"name":"a"}]}`, admin, http.StatusCreated, nil)

	assert.Contains(t, created, `"tags":[{"name":"a"}]`)
	added := send(http.MethodPost, tags+"/b", "", admin, http.StatusCreated, nil)
	assert.Contains(t, added, `"created_at"`)
	assert.JSONEq(t, `{"tags":[{"name":"b"},{"name":"a"}]}`,
		send(http.MethodGet, tags, "", member, http.StatusOK, nil))
	assert.JSONEq(t, `{"tags":[{"name":"a"}]}`,
		send(http.MethodGet, tags+"?marker=b&limit=1", "", member, http.StatusOK, nil))
	assert.JSONEq(t, `{"tags":[{"name":"c"}]}`, send(http.MethodPost, tags, `{"tags":[{"name":"c"}]}`, admin,
		http.StatusCreated, map[string]string{"X-Openstack-Append": "True"}))
	assert.Contains(t, send(http.MethodGet, namespace, "", member, http.StatusOK, nil),
		`"tags":[{"name":"c"},{"name":"b"},{"name":"a"}]`)
	send(http.MethodPost, tags, `{"tags":[{"name":"d"},{"name":"d"}]}`, admin, http.StatusConflict, nil)
	send(http.MethodPost, tags, `{"tags":[]}`, admin, http.StatusCreated, nil)
	send(http.MethodPost, tags, `{"tags":[{"name":"d"},{"name":"e"}]}`, admin, http.StatusCreated, nil)
	assert.JSONEq(t, `{"tags":[{"name":"d"},{"name":"e"}]}`,
		send(http.MethodGet, tags+"?sort_key=name&sort_dir=asc", "", member, http.StatusOK, nil))
	assert.Contains(t, send(http.MethodPut, tags+"/d", `{"name":"f"}`, admin, http.StatusOK, nil), `"name":"f"`)

	for _, test := range []struct {
		method, path, body, token string
		status                    int
		message                   string
	}{
		{http.MethodGet, tags + "/d", "", member, http.StatusNotFound, "Could not find metadata tag d"},
		{http.MethodPost, tags + "/e", "", admin, http.StatusConflict,
			"A metadata tag with name=e already exists in namespace=cpu."},
		{http.MethodPost, tags + "/x", "", member, http.StatusForbidden,
			"You are not authorized to complete add_metadef_tag action."},
		{http.MethodPost, tags + "/" + strings.Repeat("x", 81), "", admin, http.StatusBadRequest,
			"Provided object does not match schema 'tag'"},
		{http.MethodPut, tags + "/e", `{"name":"😀"}`, admin, http.StatusBadRequest,
			"Couldn't update metadata tag: Name can't contain 4 byte unicode characters."},
		{http.MethodPost, tags, `{}`, admin, http.StatusInternalServerError, ""},
		{http.MethodPost, tags, `{"tags":[{}]}`, admin, http.StatusBadRequest,
			"Provided object does not match schema 'tags'"},
		{http.MethodGet, tags + "?sort_key=other", "", member, http.StatusInternalServerError, ""},
		{http.MethodGet, tags + "?limit=-1", "", member, http.StatusBadRequest, "limit param must be positive"},
		{http.MethodGet, metadefNamespacesPath + "/none/tags", "", member, http.StatusNotFound,
			"Namespace none not found"},
		{http.MethodPost, metadefNamespacesPath, `{"namespace":"twice","tags":[{"name":"a"},{"name":"a"}]}`,
			admin, http.StatusConflict, "A metadata tag with name=a already exists"},
		{http.MethodGet, metadefNamespacesPath + "/twice", "", admin, http.StatusNotFound, "was not found."},
	} {
		assert.Contains(t, send(test.method, test.path, test.body, test.token, test.status, nil), test.message)
	}

	assert.Contains(t, send(http.MethodGet, "/image/v2/schemas/metadefs/tags", "", member, http.StatusOK, nil),
		`"name":"tags"`)

	send(http.MethodDelete, tags+"/e", "", admin, http.StatusNoContent, nil)
	send(http.MethodDelete, tags, "", admin, http.StatusNoContent, nil)

	assert.JSONEq(t, `{"tags":[]}`, send(http.MethodGet, tags, "", member, http.StatusOK, nil))
}
