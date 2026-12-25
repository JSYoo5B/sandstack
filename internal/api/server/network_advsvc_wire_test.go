package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
func TestAdvancedServiceRoleReachesOtherProjectsWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, f.instance, path, body, f.admin)
	}
	network := create(networksPath, `{"network":{}}`)
	port := create("/network/v2.0/ports", `{"port":{"network_id":"`+network+`"}}`)
	project, err := projects.Create(t.Context(), domainAdminClient(t, f.instance, false),
		projects.CreateOpts{Name: "advanced-service", DomainID: "default"}).Extract()
	require.NoError(t, err)
	token := newTagCreateRoleClient(t, f.instance, project.ID, "advsvc").Token()

	for _, step := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, networksPath + "/" + network, "", http.StatusOK},
		{http.MethodPut, networksPath + "/" + network, `{"network":{"name":"n"}}`, http.StatusForbidden},
		{http.MethodGet, networksPath + "/" + network + "/tags", "", http.StatusOK},
		{http.MethodPut, "/network/v2.0/ports/" + port + "/tags/a", "", http.StatusCreated},
		{http.MethodGet, "/network/v2.0/ports/" + port + "/tags/a", "", http.StatusNoContent},
		{http.MethodPost, "/network/v2.0/ports", `{"port":{"network_id":"` + network + `"}}`, http.StatusForbidden},
		{http.MethodGet, "/network/v2.0/ports/" + port, "", http.StatusNotFound},
	} {
		status, data := f.send(t, step.method, step.path, step.body, token)
		assert.Equal(t, step.status, status, "%s %s: %s", step.method, step.path, data)
	}
	status, data := f.send(t, http.MethodGet, "/network/v2.0/ports", "", token)
	require.Equal(t, http.StatusOK, status, data)
	assert.Empty(t, listedIDs(t, []byte(data), "ports"))
}
