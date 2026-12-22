package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImagePatchOperationsAndPointers(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "patched"}).Extract()
	require.NoError(t, err)
	detail := imagesPath + "/" + created.ID
	patch := func(mediaType, payload string) (int, map[string]any) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPatch, detail, payload, map[string]string{
			"X-Auth-Token": provider.Token(), "Content-Type": mediaType, "Accept": "application/json",
		})
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		return status, decoded
	}
	const current = "application/openstack-images-v2.1-json-patch"
	const legacy = "application/openstack-images-v2.0-json-patch"

	status, image := patch(current, `[
		{"op":"add","path":"/a~1b~0c","value":"escaped"},
		{"op":"add","path":"/ 역할 ","value":"spaced"},
		{"op":"add","path":"/name","value":"renamed"},
		{"op":"replace","path":"/a~1b~0c","value":"replaced"},
		{"op":"add","path":"/gone","value":"soon"},
		{"op":"remove","path":"/gone","value":"ignored"}
	]`)
	require.Equal(t, http.StatusOK, status, "%v", image)
	assert.Equal(t, "replaced", image["a/b~c"])
	assert.Equal(t, "spaced", image["역할"])
	assert.Equal(t, "renamed", image["name"])
	assert.NotContains(t, image, "gone")

	status, image = patch(legacy, `[{"add":"/role","value":"guest"}]`)
	require.Equal(t, http.StatusOK, status, "%v", image)

	for _, test := range []struct {
		mediaType string
		payload   string
		status    int
		message   string
	}{
		{current, `{}`, 400, "Request body must be a JSON array of operation objects."},
		{current, `[1]`, 400, "Operations must be JSON objects."},
		{current, `nope`, 400, "Malformed JSON in request body."},
		{current, `[{"path":"/name"}]`, 400, "Unable to find `op` in JSON Schema change."},
		{current, `[{"op":"move","path":"/name"}]`, 400, "Invalid operation: `move`."},
		{current, `[{"op":"add"}]`, 400, "Unable to find 'path' in JSON Schema change"},
		{current, `[{"op":"add","path":"name","value":1}]`, 400, "Pointer `name` does not start with \"/\"."},
		{current, `[{"op":"add","path":"/a//b","value":1}]`, 400, "contains adjacent \"/\"."},
		{current, `[{"op":"add","path":"/a~2","value":1}]`, 400, "not part of a recognized escape sequence."},
		{current, `[{"op":"add","path":"/a/b","value":"x"}]`, 400, "Invalid JSON pointer for this resource: '/a/b'"},
		{current, `[{"op":"add","path":"/name"}]`, 400, `Operation "add" requires a member named "value".`},
		{current, `[{"op":"add","path":"/protected","value":"yes"}]`, 400,
			"Failed validating 'type' in schema['properties']['protected']:"},
		{current, `[{"op":"add","path":"/os_encrypt_key_id","value":"x"}]`, 403,
			"cannot be changed after image creation."},
		{current, `[{"op":"remove","path":"/name"}]`, 403, "Property name may not be removed."},
		{current, `[{"op":"replace","path":"/locations","value":[]}]`, 403, "Cannot set locations to empty list."},
		{current, `[{"op":"add","path":"/locations/-","value":{"url":"u","metadata":{}}}]`, 403,
			"It's not allowed to add locations if locations are invisible."},
		{current, `[{"op":"replace","path":"/name","value":"lost"},{"op":"remove","path":"/missing"}]`, 409,
			"Property missing does not exist."},
		{legacy, `[{"add":"/role","value":"again"}]`, 409, "Property role already present."},
		{legacy, `[{"add":"/name","value":"again"}]`, 409, "Property name already present."},
		{legacy, `[{"add":"/x","remove":"/x"}]`, 400, "must contain only one member"},
	} {
		status, failure := patch(test.mediaType, test.payload)
		require.Equal(t, test.status, status, "%s: %v", test.payload, failure)
		assert.Contains(t, failure["message"], test.message, test.payload)
	}
	read, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "renamed", read.Name)
}
