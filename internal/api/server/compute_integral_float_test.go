package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L753-L762
func TestNovaIntegralFloatServerCreateWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	prepareBootNetwork(t, clients.network)
	create := func(fields string) (int, string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web",`+fields+`}}`, auth)
		return status, string(body)
	}
	image := `"imageRef":"` + fixtureImageID + `",`
	blank := `"block_device_mapping_v2":[{"source_type":"image","destination_type":"local",` +
		`"uuid":"` + fixtureImageID + `","boot_index":0.0},` +
		`{"source_type":"blank","destination_type":"volume","volume_size":`

	status, body := create(image + `"flavorRef":"1","min_count":2.0,"max_count":2.0,"return_reservation_id":true`)
	require.Equal(t, http.StatusAccepted, status, body)
	status, _, listed := request(t, instance, http.MethodGet, computePath+"/servers", "", auth)
	require.Equal(t, http.StatusOK, status)
	var servers struct {
		Servers []json.RawMessage `json:"servers"`
	}
	require.NoError(t, json.Unmarshal(listed, &servers))
	assert.Len(t, servers.Servers, 3)

	status, body = create(image + `"flavorRef":1.0`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, body, "Flavor 1.0 could not be found.")

	status, body = create(image + `"flavorRef":"1",` + blank + `1.0}]`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, body, "Block Device Mapping is Invalid: Invalid volume_size.")

	status, body = create(image + `"flavorRef":"1",` + blank + `1}]`)
	assert.Equal(t, http.StatusAccepted, status, body)
}
