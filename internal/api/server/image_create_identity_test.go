package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageCreateWithIDAndTags(t *testing.T) {
	const id = "11111111-2222-4333-8444-55555555aaaa"
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]

	created, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "chosen", ID: id, Tags: []string{"b", "a", "b"},
	}).Extract()
	require.NoError(t, err)
	read, err := images.Get(t.Context(), client, id).Extract()

	require.NoError(t, err)
	assert.Equal(t, id, created.ID)
	assert.Equal(t, []string{"a", "b"}, read.Tags)

	auth := map[string]string{"X-Auth-Token": provider.Token()}
	conflict := func() {
		status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"id":"`+id+`"}`, auth)
		assert.Equal(t, http.StatusConflict, status)
		assert.Contains(t, string(body), "Image ID "+id+" already exists!")
	}
	conflict()
	require.NoError(t, images.Delete(t.Context(), client, id).ExtractErr())
	conflict()
}

func TestImageNullValues(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	fields := func(body []byte) map[string]json.RawMessage {
		var decoded map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		return decoded
	}

	status, _, body := request(t, instance, http.MethodPost, imagesPath,
		`{"container_format":null,"kernel_id":null}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	created := fields(body)
	assert.Equal(t, "null", string(created["name"]))
	assert.Equal(t, "null", string(created["kernel_id"]))
	assert.NotContains(t, created, "ramdisk_id")

	var id string
	require.NoError(t, json.Unmarshal(created["id"], &id))
	patch := map[string]string{
		"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	status, _, body = request(t, instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"replace","path":"/name","value":""},{"op":"add","path":"/ramdisk_id","value":null}]`, patch)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, `""`, string(fields(body)["name"]))
	assert.Equal(t, "null", string(fields(body)["ramdisk_id"]))

	status, _, body = request(t, instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"replace","path":"/name","value":null},{"op":"remove","path":"/kernel_id"}]`, patch)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, "null", string(fields(body)["name"]))
	assert.NotContains(t, fields(body), "kernel_id")

	for field, kind := range map[string]string{
		"visibility": "string", "protected": "boolean", "os_hidden": "boolean",
		"min_disk": "integer", "min_ram": "integer", "tags": "array", "id": "string",
	} {
		refusal := "not of type '" + kind + "'"
		status, _, body = request(t, instance, http.MethodPost, imagesPath, `{"`+field+`":null}`, auth)
		assert.Equal(t, http.StatusBadRequest, status, field)
		assert.Contains(t, string(body), "not of type", "%s %s", field, refusal)
		if field == "id" {
			continue
		}
		status, _, body = request(t, instance, http.MethodPatch, imagesPath+"/"+id,
			`[{"op":"replace","path":"/`+field+`","value":null}]`, patch)
		assert.NotEqual(t, http.StatusOK, status, field)
		assert.Contains(t, string(body), refusal, field)
	}
}

func TestImageCreateCheckOrder(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	for name, test := range map[string]struct {
		body   string
		status int
		text   string
	}{
		"schema order between base attributes": {
			`{"visibility":"wide","name":5}`, http.StatusBadRequest, "5 is not of type",
		},
		"base attribute before custom property": {
			`{"color":5,"os_distro":6}`, http.StatusBadRequest, "6 is not of type 'string'",
		},
		"attribute before a tag item": {
			`{"tags":[7],"color":5}`, http.StatusBadRequest, "5 is not of type 'string'",
		},
		"schema before factory": {
			`{"locations":"x"}`, http.StatusBadRequest, "is not of type 'array'",
		},
		"encryption before factory": {
			`{"status":"active","os_encrypt_format":"LUKSv1"}`, http.StatusBadRequest, "incomplete",
		},
		"policy before factory": {
			`{"status":"active","visibility":"public"}`, http.StatusForbidden, "publicize_image",
		},
		"factory": {
			`{"status":"active"}`, http.StatusForbidden, "Attribute 'status' is read-only.",
		},
	} {
		status, _, body := request(t, instance, http.MethodPost, imagesPath, test.body, auth)

		assert.Equal(t, test.status, status, name)
		assert.Contains(t, string(body), test.text, name)
	}
}
