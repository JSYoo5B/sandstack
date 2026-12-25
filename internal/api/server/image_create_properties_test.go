package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageCreateCustomProperties(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	created, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "annotated", Properties: map[string]string{"team": "blue", "os_distro": "ubuntu"},
	}).Extract()
	require.NoError(t, err)
	read, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "blue", read.Properties["team"])
	assert.Equal(t, "ubuntu", read.Properties["os_distro"])

	status, _, body := request(t, instance, http.MethodPost, imagesPath,
		`{"name":"nullable","kernel_id":null,"os_hash_algo":"sha1"}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	status, _, body = request(t, instance, http.MethodPost, imagesPath,
		`{"name":"newline","kernel_id":"11111111-1111-4111-8111-111111111111\n"}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	properties := func(count int) string {
		fields := map[string]string{"name": "many"}
		for i := range count {
			fields[fmt.Sprintf("p%d", i)] = "v"
		}
		encoded, err := json.Marshal(fields)
		require.NoError(t, err)
		return string(encoded)
	}
	status, _, body = request(t, instance, http.MethodPost, imagesPath, properties(128), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for _, test := range []struct {
		body    string
		status  int
		message string
	}{
		{properties(129), http.StatusRequestEntityTooLarge, "Attempted: 129, Maximum: 128"},
		{`{"name":"x","team":1}`, http.StatusBadRequest,
			"Provided object does not match schema 'image': 1 is not of type 'string'\n\n" +
				"Failed validating 'type' in schema['additionalProperties']:\n    {'type': 'string'}\n\n" +
				"On instance['team']:\n    1"},
		{`{"name":"x","kernel_id":"abc"}`, http.StatusBadRequest, "'abc' does not match"},
		{`{"name":"x","` + strings.Repeat("k", 256) + `":"v"}`, http.StatusBadRequest,
			"Custom property should not be greater than 255 characters."},
		{`{"name":"x","direct_url":"v"}`, http.StatusForbidden, "Attribute 'direct_url' is read-only."},
		{`{"name":"x","checksum":"v"}`, http.StatusForbidden, "Attribute 'checksum' is read-only."},
		{`{"name":"x","location":"v"}`, http.StatusForbidden, "Attribute 'location' is reserved."},
		{`{"name":"x","os_glance_a":"v"}`, http.StatusForbidden, "Attribute 'os_glance_a' is reserved."},
		{`{"name":"x","locations":[]}`, http.StatusForbidden, "Attribute 'locations' is reserved."},
		{`{"name":"x","size":100000000000000000000}`, http.StatusForbidden, "Attribute 'size' is read-only."},
		{`{"name":"x","virtual_size":1e30}`, http.StatusForbidden, "Attribute 'virtual_size' is read-only."},
		{`{"name":"x","size":1.5}`, http.StatusBadRequest, "1.5 is not of type 'null', 'integer'"},
		{`{"name":"x","locations":["a"]}`, http.StatusBadRequest,
			"'a' is not of type 'object'\n\nFailed validating 'type' in schema['properties']['locations']['items']:"},
		{`{"name":"x","locations":[{"url":"v"}]}`, http.StatusBadRequest, "'metadata' is a required property"},
		{`{"name":"x","locations":[1],"team":1}`, http.StatusBadRequest, "1 is not of type 'string'"},
		{`{"name":"x","os_encrypt_format":"LUKSv1"}`, http.StatusBadRequest,
			"the mandatory encryption parameter 'os_encrypt_key_id' is missing."},
	} {
		headers := map[string]string{"X-Auth-Token": provider.Token(), "Accept": "application/json"}
		status, _, body := request(t, instance, http.MethodPost, imagesPath, test.body, headers)
		require.Equal(t, test.status, status, "%s", body)
		var failure struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(body, &failure))
		assert.Contains(t, failure.Message, test.message)
	}
}
