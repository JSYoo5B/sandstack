package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func uploadPropertyImage(t *testing.T, instance *httptest.Server, token, body string) string {
	t.Helper()
	auth := map[string]string{"X-Auth-Token": token}
	id := createWireImage(t, instance, auth, body)
	status, _, response := request(t, instance, http.MethodPut, imagesPath+"/"+id+"/file", "disk",
		map[string]string{"X-Auth-Token": token, "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", response)
	return id
}

func requireImageProperties(t *testing.T, server json.RawMessage, expected string) {
	t.Helper()
	var view struct {
		Image map[string]json.RawMessage `json:"image"`
	}
	require.NoError(t, json.Unmarshal(server, &view))
	require.Contains(t, view.Image, "properties", "%s", server)
	assert.JSONEq(t, expected, string(view.Image["properties"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L621-L650
func TestNovaEmbeddedImagePropertiesWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	long := strings.Repeat("a", 254) + "é"
	imageID := uploadPropertyImage(t, instance, token, `{"name":"tagged","container_format":"bare",
		"disk_format":"raw","os_distro":"ubuntu","architecture":"x86_64","hw_disk_bus":"scsi",
		"os_command_line":"`+long+`","custom_key":"hidden"}`)
	rebuildID := uploadPropertyImage(t, instance, token,
		`{"name":"other","container_format":"bare","disk_format":"raw","os_type":"linux"}`)
	status, _, body := computeVersionCall(t, instance, token, "2.98", http.MethodPost, "/servers",
		`{"server":{"name":"guest","imageRef":"`+imageID+`","flavorRef":"1","networks":"none"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var id string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &id))
	expected := `{"os_distro":"ubuntu","architecture":"x86_64","hw_disk_bus":"scsi",
		"os_command_line":"` + strings.Repeat("a", 254) + `"}`
	call := func(version, method, path, body string) []byte {
		status, _, response := computeVersionCall(t, instance, token, version, method, path, body)
		require.Contains(t, []int{http.StatusOK, http.StatusAccepted}, status, "%s", response)
		var envelope struct {
			Server  json.RawMessage   `json:"server"`
			Servers []json.RawMessage `json:"servers"`
		}
		require.NoError(t, json.Unmarshal(response, &envelope))
		if envelope.Server != nil {
			return envelope.Server
		}
		for _, server := range envelope.Servers {
			if strings.Contains(string(server), id) {
				return server
			}
		}
		require.Fail(t, "server not listed", "%s", response)
		return nil
	}

	requireImageProperties(t, call("2.98", http.MethodGet, "/servers/"+id, ""), expected)
	requireImageProperties(t, call("2.98", http.MethodGet, "/servers/detail", ""), expected)
	requireImageProperties(t,
		call("2.98", http.MethodPut, "/servers/"+id, `{"server":{"name":"renamed"}}`), expected)
	assert.NotContains(t, string(call("2.97", http.MethodGet, "/servers/"+id, "")), `"properties"`)

	rebuild := `{"rebuild":{"imageRef":"` + rebuildID + `"}}`
	rebuilt := call("2.98", http.MethodPost, "/servers/"+id+"/action", rebuild)
	requireImageProperties(t, rebuilt, `{"os_type":"linux"}`)
	requireImageProperties(t, call("2.98", http.MethodGet, "/servers/"+id, ""), `{"os_type":"linux"}`)

	clients := newBootClients(t, instance)
	clients.compute.Microversion = "2.98"
	server, err := servers.Get(t.Context(), clients.compute, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"os_type": "linux"}, server.Image["properties"])
}

func TestNovaEmbeddedImagePropertiesOfVolumeBackedServer(t *testing.T) {
	server := bootVolumeBackedServer(t)

	status, _, body := computeVersionCall(t, server.instance, server.token, "2.98", http.MethodGet,
		"/servers/"+server.id, "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `""`, string(decodeComputeObject(t, body, "server")["image"]))
}
