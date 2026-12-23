package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImagePatchRefusalsAtParseAndApply(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "refused"}).Extract()
	require.NoError(t, err)
	headers := map[string]string{
		"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	patch := func(id, payload string) (int, string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+id, payload, headers)
		return status, string(body)
	}
	missing := "00000000-0000-4000-8000-000000000000"
	tags := `["` + strings.Repeat(`a","`, 128) + `a"]`

	for _, tc := range []struct {
		id, payload string
		status      int
		message     string
	}{
		{missing, `[{"op":"add","path":"/min_disk","value":-1}]`, 404, "No image found with ID " + missing},
		{missing, `[{"op":"add","path":"/tags","value":` + tags + `}]`, 404, "No image found with ID " + missing},
		{created.ID, `[{"op":"add","path":"/min_disk","value":-1}]`, 400,
			"Invalid value '-1' for parameter 'min_disk': Cannot be a negative value"},
		{created.ID, `[{"op":"add","path":"/min_ram","value":"5"}]`, 400,
			"'5' is not of type 'integer'"},
		{created.ID, `[{"op":"add","path":"/tags","value":` + tags + `}]`, 413,
			"allowed image tags. Attempted: 129, Maximum: 128"},
		{created.ID, `[{"op":"add","path":5,"value":1}]`, 500, "either erred or is incapable"},
		{created.ID, `[{"op":"replace","path":"/locations","value":"x"}]`, 400,
			"'x' is not of type 'array'  Failed validating 'type' in schema['properties']['locations']:"},
		{created.ID, `[{"op":"add","path":"/locations/-","value":{"metadata":{}}}]`, 400,
			"'url' is a required property  Failed validating 'required' in schema['properties']['locations']['items']:"},
		{created.ID, `[{"op":"add","path":"/locations/-","value":{"url":1,"metadata":{}}}]`, 400,
			"On instance['locations'][0]['url']:     1"},
		{created.ID, `[{"op":"add","path":"/locations/-","value":{"url":"u","metadata":{},` +
			`"validation_data":{"os_hash_algo":"a","os_hash_value":"b","x":1}}}]`, 400,
			"Additional properties are not allowed ('x' was unexpected)"},
	} {
		status, body := patch(tc.id, tc.payload)

		assert.Equal(t, tc.status, status, "%s: %s", tc.payload, body)
		assert.Contains(t, body, tc.message, tc.payload)
	}

	status, body := patch(created.ID, `[{"op":"add","path":"/_private","value":"kept"}]`)

	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"_private":"kept"`)
}
