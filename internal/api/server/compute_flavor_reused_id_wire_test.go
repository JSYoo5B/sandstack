package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4466-L4518
func TestComputeResizeToAFlavorReusingTheDeletedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := computeRoleToken(t, instance, projectID, "member")
	create := `{"flavor":{"id":"private","name":"private","ram":64,"vcpus":1,"disk":1,
		"os-flavor-access:is_public":false}}`
	call := func(token, method, path, body string) (int, []byte) {
		t.Helper()
		status, _, response := computeCall(t, instance, token, method, path, body)
		return status, response
	}
	accept := func(method, path, body string) {
		t.Helper()
		status, response := call(admin, method, path, body)
		require.Less(t, status, http.StatusMultipleChoices, "%s", response)
	}
	accept(http.MethodPost, "/flavors", create)
	action := "/servers/" + bootImageServer(t, clients.compute, "web", fixtureImageID) + "/action"
	resize := `{"resize":{"flavorRef":"private"}}`
	memberStatus, refused := call(member, http.MethodPost, action, resize)
	accept(http.MethodPost, action, resize)
	accept(http.MethodPost, action, `{"confirmResize":null}`)
	accept(http.MethodDelete, "/flavors/private", "")
	accept(http.MethodPost, "/flavors", create)

	status, body := call(admin, http.MethodPost, action, resize)

	assert.Equal(t, http.StatusBadRequest, memberStatus)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Flavor private could not be found."}}`, string(refused))
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}
