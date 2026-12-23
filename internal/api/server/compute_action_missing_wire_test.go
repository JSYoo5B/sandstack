package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L150-L163
func TestNovaMissingInstanceActionNamesTheRequest(t *testing.T) {
	call := hostAdminCall(t)

	status, body := call(http.MethodGet, "/servers/"+fixtureServerID+"/os-instance-actions/req-missing", "2.1", "")

	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Action req-missing not found"}}`, string(body))
}
