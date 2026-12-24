package server_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	containerFormatSchemaRepr = "{'type': ['null', 'string'],\n" +
		"     'description': 'Format of the container',\n" +
		"     'enum': [None,\n" +
		"              'ami',\n              'ari',\n              'aki',\n              'bare',\n" +
		"              'ovf',\n              'ova',\n              'docker',\n              'compressed',\n              'luks']}"
	diskFormatSchemaRepr = "{'type': ['null', 'string'],\n" +
		"     'description': 'Format of the disk',\n" +
		"     'enum': [None,\n" +
		"              'ami',\n              'ari',\n              'aki',\n              'vhd',\n" +
		"              'vhdx',\n              'vmdk',\n              'raw',\n              'qcow2',\n" +
		"              'vdi',\n              'iso',\n              'ploop']}"
	diskFormatEnumRepr = "[None, 'ami', 'ari', 'aki', 'vhd', 'vhdx', 'vmdk', 'raw', 'qcow2', 'vdi', 'iso', 'ploop']"
)

func formatSchemaMessage(field, validator, message, schema, instance string) string {
	return strings.ReplaceAll("Provided object does not match schema 'image': "+message+"\n\n"+
		"Failed validating '"+validator+"' in schema['properties']['"+field+"']:\n"+
		"    "+schema+"\n\n"+
		"On instance['"+field+"']:\n"+
		"    "+instance, "\n", " ")
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/config.py#L94-L107
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1327-L1333
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1450-L1483
func TestGlanceAcceptsDefaultImageFormatsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	jsonHeaders := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"}
	patchHeaders := map[string]string{
		"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	pairs := [][2]string{
		{"ami", "ami"}, {"ari", "ari"}, {"aki", "aki"}, {"bare", "vhd"}, {"ovf", "vhdx"}, {"ova", "vmdk"},
		{"docker", "raw"}, {"compressed", "qcow2"}, {"bare", "vdi"}, {"bare", "iso"}, {"bare", "ploop"},
	}

	for _, pair := range pairs {
		status, _, body := request(t, instance, http.MethodPost, imagesPath,
			fmt.Sprintf(`{"name":"formats","container_format":%q,"disk_format":%q}`, pair[0], pair[1]), jsonHeaders)

		require.Equal(t, http.StatusCreated, status, "%v: %s", pair, body)
		var created map[string]any
		require.NoError(t, json.Unmarshal(body, &created))
		assert.Equal(t, pair[0], created["container_format"])
		assert.Equal(t, pair[1], created["disk_format"])

		status, _, body = request(t, instance, http.MethodPatch, imagesPath+"/"+created["id"].(string),
			fmt.Sprintf(`[{"op":"replace","path":"/disk_format","value":%q}]`, pairs[len(pairs)-1][1]), patchHeaders)

		require.Equal(t, http.StatusOK, status, "%v: %s", pair, body)
		var updated map[string]any
		require.NoError(t, json.Unmarshal(body, &updated))
		assert.Equal(t, "ploop", updated["disk_format"])
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/schema.py#L34-L38
func TestGlanceRejectsUnknownImageFormatsWithSchemaErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	jsonHeaders := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"}
	patchHeaders := map[string]string{
		"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"name":"format errors"}`, jsonHeaders)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))

	for _, test := range []struct {
		name, field, value, message string
	}{
		{"unknown disk format", "disk_format", `"qcow3"`, formatSchemaMessage("disk_format", "enum",
			"'qcow3' is not one of "+diskFormatEnumRepr, diskFormatSchemaRepr, "'qcow3'")},
		{"uppercase container format", "container_format", `"BARE"`, formatSchemaMessage("container_format", "enum",
			"'BARE' is not one of [None, 'ami', 'ari', 'aki', 'bare', 'ovf', 'ova', 'docker', 'compressed', 'luks']",
			containerFormatSchemaRepr, "'BARE'")},
		{"empty disk format", "disk_format", `""`, formatSchemaMessage("disk_format", "enum",
			"'' is not one of "+diskFormatEnumRepr, diskFormatSchemaRepr, "''")},
		{"integer disk format", "disk_format", `5`, formatSchemaMessage("disk_format", "type",
			"5 is not of type 'null', 'string'", diskFormatSchemaRepr, "5")},
		{"float container format", "container_format", `1e6`, formatSchemaMessage("container_format", "type",
			"1000000.0 is not of type 'null', 'string'", containerFormatSchemaRepr, "1000000.0")},
		{"boolean disk format", "disk_format", `true`, formatSchemaMessage("disk_format", "type",
			"True is not of type 'null', 'string'", diskFormatSchemaRepr, "True")},
		{"object disk format", "disk_format", `{"b":[1,null],"a":"x"}`, formatSchemaMessage("disk_format", "type",
			"{'b': [1, None], 'a': 'x'} is not of type 'null', 'string'", diskFormatSchemaRepr,
			"{'b': [1, None], 'a': 'x'}")},
	} {
		t.Run(test.name, func(t *testing.T) {
			createStatus, _, createBody := request(t, instance, http.MethodPost, imagesPath,
				fmt.Sprintf(`{"name":"bad format",%q:%s}`, test.field, test.value), jsonHeaders)
			patchStatus, _, patchBody := request(t, instance, http.MethodPatch, imagesPath+"/"+created.ID,
				fmt.Sprintf(`[{"op":"replace","path":"/%s","value":%s}]`, test.field, test.value), patchHeaders)

			assert.Equal(t, http.StatusBadRequest, createStatus, "%s", createBody)
			assert.Equal(t, test.message, glanceErrorMessage(t, createBody))
			assert.Equal(t, http.StatusBadRequest, patchStatus, "%s", patchBody)
			assert.Equal(t, test.message, glanceErrorMessage(t, patchBody))
		})
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L597-L697
func TestGlanceUploadInspectsDefaultDiskFormatsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	vhd := make([]byte, 1024)
	copy(vhd, "conectix")
	binary.BigEndian.PutUint64(vhd[40:48], 1<<30)

	for _, test := range []struct {
		name, containerFormat, diskFormat, data string
		status                                  int
		virtualSize                             any
		message                                 string
	}{
		{"vhd", "bare", "vhd", string(vhd), http.StatusNoContent, float64(1 << 30), ""},
		{"raw", "bare", "raw", "raw bytes", http.StatusNoContent, float64(9), ""},
		{"uninspectable ami", "bare", "ami", "kernel", http.StatusNoContent, nil, ""},
		{"ovf container", "ovf", "vmdk", "not a vmdk", http.StatusNoContent, nil, ""},
		{"raw data for vhd", "bare", "vhd", "hello", http.StatusUnsupportedMediaType, nil,
			"Image disk_format vhd does not match stream data raw"},
		{"short vhd", "bare", "vhd", "conectix", http.StatusUnsupportedMediaType, nil,
			"Incomplete file cannot be safety checked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, imagesPath,
				fmt.Sprintf(`{"name":"upload formats","container_format":%q,"disk_format":%q}`,
					test.containerFormat, test.diskFormat),
				map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
			require.Equal(t, http.StatusCreated, status, "%s", body)
			var created struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(body, &created))

			status, _, body = request(t, instance, http.MethodPut, imagesPath+"/"+created.ID+"/file", test.data,
				map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream"})

			assert.Equal(t, test.status, status, "%s", body)
			if test.message != "" {
				assert.Equal(t, test.message, glanceUnsupportedMediaDetail(t, "application/octet-stream", body))
			}
			status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+created.ID, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var image map[string]any
			require.NoError(t, json.Unmarshal(body, &image))
			assert.Equal(t, test.virtualSize, image["virtual_size"])
		})
	}
}
