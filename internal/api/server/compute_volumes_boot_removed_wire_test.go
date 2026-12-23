package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes_boot.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L657-L667
func TestNovaRemovedVolumesBootWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	item := "/os-volumes_boot/" + fixtureServerID

	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, "/os-volumes_boot?bogus=1", ""},
		{http.MethodGet, "/os-volumes_boot/detail", ""},
		{http.MethodPost, "/os-volumes_boot", `{}`},
		{http.MethodGet, item, ""},
		{http.MethodPut, item, `{"server":{"name":"renamed"}}`},
		{http.MethodDelete, item, ""},
		{http.MethodPost, item + "/action", `{"os-stop":null}`},
	} {
		status, headers, body := computeVersionCall(t, instance, token, "2.103", request.method, request.path,
			request.body)

		requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.",
			status, headers, body)
	}
	status, _, body := computeVersionCall(t, instance, token, "2.103", http.MethodPost, item+"/action",
		`{"pause":null}`)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, token, "2.103", http.MethodPost, "/os-volumes_boot", `{`)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)

	status, headers, body := computeVersionCall(t, instance, token, "2.102", http.MethodGet, item, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Len(t, headers.Values("OpenStack-API-Version"), 1)
	assert.Contains(t, string(body), `"status":"ACTIVE"`)
	status, _, body = computeVersionCall(t, instance, token, "2.102", http.MethodPost, item+"/action",
		`{"os-stop":null}`)
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}
