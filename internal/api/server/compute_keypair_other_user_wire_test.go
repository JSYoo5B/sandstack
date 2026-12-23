package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/keypairs.py
func TestComputeAdministratorManagesAnotherUsersKeyPair(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := computeRoleToken(t, instance, projectID, "member")
	const theirs = "/os-keypairs/theirs?user_id=someone"
	call := func(token, method, path, body string) (int, string) {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, token, "2.10", method, path, body)
		return status, string(response)
	}

	createStatus, created := call(admin, http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"theirs","user_id":"someone"}}`)

	require.Equal(t, http.StatusCreated, createStatus, "%s", created)
	ownStatus, own := call(admin, http.MethodGet, "/os-keypairs/theirs", "")
	assert.Equal(t, http.StatusNotFound, ownStatus, "%s", own)
	shownStatus, shown := call(admin, http.MethodGet, theirs, "")
	assert.Equal(t, http.StatusOK, shownStatus, "%s", shown)
	listedStatus, listed := call(admin, http.MethodGet, "/os-keypairs?user_id=someone", "")
	assert.Equal(t, http.StatusOK, listedStatus, "%s", listed)
	assert.Contains(t, listed, `"name":"theirs"`)
	refusedStatus, refused := call(member, http.MethodDelete, theirs, "")
	assert.Equal(t, http.StatusForbidden, refusedStatus, "%s", refused)
	deletedStatus, deleted := call(admin, http.MethodDelete, theirs, "")
	assert.Equal(t, http.StatusNoContent, deletedStatus, "%s", deleted)
}
