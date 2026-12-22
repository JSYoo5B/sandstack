package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConcurrentServerVolumeAndPortChurnLeaksNothing(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	volumes := strings.TrimPrefix(clients.volume.ServiceURL("volumes"), instance.URL)
	volumeLimits := strings.TrimPrefix(clients.volume.ServiceURL("limits"), instance.URL)
	ports := strings.TrimPrefix(clients.network.ServiceURL("ports"), instance.URL)
	usage := strings.TrimPrefix(clients.network.ServiceURL("quotas", projectID, "details.json"), instance.URL)
	serversPath := computePath + "/servers"

	snapshot := func() []string {
		t.Helper()
		var bodies []string
		for _, path := range []string{
			computePath + "/limits", serversPath, volumes, volumeLimits, ports + "?fields=id&fields=device_id", usage,
		} {
			reply := concurrentCall(t, instance, member, http.MethodGet, path, "")
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusOK, reply.status, "%s: %s", path, reply.body)
			bodies = append(bodies, string(reply.body))
		}
		return bodies
	}
	call := func(method, path, body string, want ...int) wireReply {
		reply := concurrentCall(t, instance, member, method, path, body)
		assert.NoError(t, reply.err)
		assert.Contains(t, want, reply.status, "%s %s: %s", method, path, reply.body)
		return reply
	}
	createdID := func(path, key, body string, want int) string {
		var wrapped map[string]json.RawMessage
		var resource struct{ ID string }
		reply := call(http.MethodPost, path, body, want)
		assert.NoError(t, json.Unmarshal(reply.body, &wrapped))
		assert.NoError(t, json.Unmarshal(wrapped[key], &resource))
		return resource.ID
	}
	before := snapshot()

	concurrently(4, func(int) wireReply {
		for range 4 {
			volumeID := createdID(volumes, "volume", `{"volume":{"size":1}}`, http.StatusAccepted)
			call(http.MethodPut, "/_sandstack/volume/volumes/"+volumeID+"/complete-create", "", http.StatusNoContent)
			portID := createdID(ports, "port", `{"port":{"network_id":"`+fixtureNetworkID+`"}}`, http.StatusCreated)
			serverID := createdID(serversPath, "server", `{"server":{"name":"churn","imageRef":"`+fixtureImageID+
				`","flavorRef":"1","networks":[{"port":"`+portID+`"}]}}`, http.StatusAccepted)
			server := serversPath + "/" + serverID
			attach := `{"volumeAttachment":{"volumeId":"` + volumeID + `"}}`
			concurrently(2, func(int) wireReply {
				return call(http.MethodPost, server+"/os-volume_attachments", attach,
					http.StatusOK, http.StatusBadRequest)
			})
			added := call(http.MethodPost, server+"/os-interface",
				`{"interfaceAttachment":{"net_id":"`+fixtureNetworkID+`"}}`, http.StatusOK)
			var wrapped struct {
				Interface struct {
					PortID string `json:"port_id"`
				} `json:"interfaceAttachment"`
			}
			assert.NoError(t, json.Unmarshal(added.body, &wrapped))
			call(http.MethodDelete, server+"/os-interface/"+wrapped.Interface.PortID, "", http.StatusAccepted)
			call(http.MethodDelete, server+"/os-volume_attachments/"+volumeID, "", http.StatusAccepted)

			concurrently(3, func(i int) wireReply {
				switch i {
				case 0:
					return call(http.MethodPost, server+"/os-volume_attachments", attach,
						http.StatusOK, http.StatusNotFound)
				case 1:
					return call(http.MethodPost, server+"/os-interface",
						`{"interfaceAttachment":{"net_id":"`+fixtureNetworkID+`"}}`,
						http.StatusOK, http.StatusNotFound)
				}
				return call(http.MethodDelete, server, "", http.StatusNoContent)
			})

			call(http.MethodDelete, ports+"/"+portID, "", http.StatusNoContent)
			call(http.MethodDelete, volumes+"/"+volumeID, "", http.StatusAccepted)
			call(http.MethodPut, "/_sandstack/volume/volumes/"+volumeID+"/complete-delete", "",
				http.StatusNoContent, http.StatusNotFound)
		}
		return wireReply{}
	})

	assert.Equal(t, before, snapshot())
}
