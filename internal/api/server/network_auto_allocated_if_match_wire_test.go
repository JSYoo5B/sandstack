package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L89-L94
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/revisions/revision_plugin.py
func TestAutoAllocatedTopologyRefusesARevisionMatchWire(t *testing.T) {
	fixture := newAutoAllocationFixture(t)
	fixture.markDefaults(t)
	fixture.send(t, http.MethodGet, networkPath+"/v2.0/security-groups", "", fixture.member, http.StatusOK)
	path := autoTopologyPath + fixture.project
	headers := map[string]string{"X-Auth-Token": fixture.member, "If-Match": "revision_number=1"}

	built, _, buildBody := request(t, fixture.instance, http.MethodGet, path, "", headers)
	topology := fixture.topology(t)
	read, _, _ := request(t, fixture.instance, http.MethodGet, path, "", headers)
	deleted, _, deleteBody := request(t, fixture.instance, http.MethodDelete, path, "", headers)
	kept := fixture.topology(t)

	assert.Equal(t, http.StatusConflict, built)
	assert.Contains(t, string(buildBody), "Deployment error: Unable to provide project private network.")
	assert.Equal(t, http.StatusOK, read)
	assert.Equal(t, http.StatusBadRequest, deleted)
	assert.Contains(t, string(deleteBody),
		"Bad auto_allocated_topologies request: Revision matching not supported for this resource.")
	assert.Equal(t, topology, kept)
}
