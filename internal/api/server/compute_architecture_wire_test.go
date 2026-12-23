package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L365-L373
func TestNovaCreateRefusesUnknownImageArchitectureWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	_, err := images.Update(t.Context(), adminImageClient(t, instance), fixtureImageID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.AddOp, Name: "hw_architecture", Value: "pdp11"},
	}).Extract()
	require.NoError(t, err)

	status, headers, body := computeCall(t, instance, clients.compute.Token(), http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Contains(t, string(body), "Invalid image metadata. Error: Architecture name")
}
