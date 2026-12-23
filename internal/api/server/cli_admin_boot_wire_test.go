package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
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

	volume, err := volumes.Create(t.Context(), adminVolumeSourceClient(t, instance, admin), volumes.CreateOpts{
		Size: 2, ImageID: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)

	booted, err := servers.Create(t.Context(), client, servers.CreateOpts{
		Name: "admin-bfv", FlavorRef: "1", Networks: []servers.Network{{UUID: network}},
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceImage, DestinationType: servers.DestinationVolume,
			UUID: fixtureImageID, VolumeSize: 2, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	_, _, bootedView := computeVersionCall(t, instance, admin, "2.1", http.MethodGet, "/servers/"+booted.ID, "")
	_, _, bootedView = computeVersionCall(t, instance, admin, "2.1", http.MethodGet, "/servers/"+booted.ID, "")

	assert.Contains(t, string(bootedView), `"status":"ACTIVE"`)
	status, _, body = computeVersionCall(t, instance, admin, "2.93", http.MethodPost,
		"/servers/"+booted.ID+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, _, rebuilt := computeVersionCall(t, instance, admin, "2.93", http.MethodGet, "/servers/"+booted.ID, "")
	_, _, rebuilt = computeVersionCall(t, instance, admin, "2.93", http.MethodGet, "/servers/"+booted.ID, "")

	assert.NotContains(t, string(rebuilt), "Failed to rebuild volume backed instance")
	assert.NotEmpty(t, volume.ID)
	assert.NotEmpty(t, created.ID)
	assert.NotEqual(t, http.StatusNotFound, status, "%s", body)
	assert.NotContains(t, string(body), "Cannot find image")
}

func adminVolumeSourceClient(t *testing.T, instance *httptest.Server, token string) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *http.DefaultClient}
	provider.SetToken(token)
	project := issueAdminToken(t, instance, "").Project.ID
	return &gophercloud.ServiceClient{
		ProviderClient: provider, Endpoint: instance.URL + "/volume/v3/" + project + "/", Type: "block-storage",
	}
}
