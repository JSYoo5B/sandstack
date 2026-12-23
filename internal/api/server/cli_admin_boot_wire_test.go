package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5ed68fc6fafe34971da4f43e6fd07e5e3/glance/api/policy.py
func TestAdministratorBootsAnotherProjectsImage(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
	createPolicyNetworkResource(t, instance, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.20.0.0/24"}}`, admin)
	client := adminComputeClient(t, instance, "2.1")

	created, err := servers.Create(t.Context(), client, servers.CreateOpts{
		Name: "admin-web", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{UUID: network}},
	}, nil).Extract()
	require.NoError(t, err)
	status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost,
		"/servers/"+created.ID+"/action", `{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)

	assert.NotEmpty(t, created.ID)
	assert.NotEqual(t, http.StatusNotFound, status, "%s", body)
	assert.NotContains(t, string(body), "Cannot find image")
}
