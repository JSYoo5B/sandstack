package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ironic lets the service role of the project named "service" see everything
// only when rbac_service_role_elevated_access is on.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conf/default.py#L513-L520
func TestBareMetalServiceRoleStaysInItsProject(t *testing.T) {
	system := newBareMetalWire(t)
	status, body := keystoneRequest(t, system.instance, system.token, http.MethodPost, "/projects",
		`{"project":{"name":"service","domain_id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	service := system.as(computeRoleToken(t, system.instance, created.Project.ID, "service"))
	hidden := system.createNode(`{"driver":"fake-hardware"}`)
	owned := system.createNode(`{"driver":"fake-hardware","owner":"` + created.Project.ID + `"}`)

	nodes := service.list("/nodes", "nodes")
	missing := service.refused(http.MethodGet, "/nodes/"+hidden, "", http.StatusNotFound)

	require.Len(t, nodes, 1)
	assert.Equal(t, owned, nodes[0]["uuid"])
	assert.Contains(t, missing, "could not be found")
}
