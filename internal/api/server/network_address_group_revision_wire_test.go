package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron stores each address in its own transaction, and every one of them
// raises the group's revision.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/address_group_db.py#L84-L149
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models/address_group.py#L23-L33
func TestAddressGroupRevisesPerAddressWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	createStatus, createBody := networkPolicySend(t, instance, http.MethodPost, addressGroupsPath,
		`{"address_group":{"addresses":["10.0.1.0/24","10.0.2.0/24","10.0.2.7/24"]}}`, token)
	require.Equal(t, http.StatusCreated, createStatus, "%s", createBody)
	created := decodeAddressGroup(t, createBody)
	path := addressGroupsPath + "/" + created.ID
	addStatus, added := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":["10.0.3.0/24","10.0.4.0/24","10.0.5.0/24","10.0.5.1/24"]}`, token)
	require.Equal(t, http.StatusOK, addStatus, "%s", added)
	removeStatus, removed := networkPolicySend(t, instance, http.MethodPut, path+"/remove_addresses",
		`{"addresses":["10.0.1.0/24","10.0.2.0/24","10.0.2.9/24"]}`, token)
	require.Equal(t, http.StatusOK, removeStatus, "%s", removed)
	emptyStatus, empty := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":[]}`, token)
	require.Equal(t, http.StatusOK, emptyStatus, "%s", empty)
	_, shown := networkPolicySend(t, instance, http.MethodGet, path, "", token)

	assert.Equal(t, 2, created.RevisionNumber)
	assert.Equal(t, 5, decodeAddressGroup(t, added).RevisionNumber)
	assert.Equal(t, 7, decodeAddressGroup(t, removed).RevisionNumber)
	assert.Equal(t, 7, decodeAddressGroup(t, empty).RevisionNumber)
	assert.Equal(t, 7, decodeAddressGroup(t, shown).RevisionNumber)
}
