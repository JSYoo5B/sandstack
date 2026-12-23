package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/apiversions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L39-L118
func TestNetworkResourceIndex(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	token := map[string]string{"X-Auth-Token": client.Token()}

	pages, err := apiversions.ListVersionResources(client, "v2.0").AllPages(t.Context())
	require.NoError(t, err)
	resources, err := apiversions.ExtractVersionResources(pages)
	require.NoError(t, err)
	versionPages, err := apiversions.ListVersions(client).AllPages(t.Context())
	require.NoError(t, err)
	versions, err := apiversions.ExtractAPIVersions(versionPages)
	require.NoError(t, err)
	anonymous, _, _ := request(t, instance, http.MethodGet, "/network/v2.0/", "", nil)
	refused, _, _ := request(t, instance, http.MethodPost, "/network/v2.0/", "{}", token)
	_, _, body := request(t, instance, http.MethodGet, "/network/v2.0/", "", token)

	assert.Equal(t, []apiversions.APIVersionResource{
		{Name: "network", Collection: "networks"},
		{Name: "subnet", Collection: "subnets"},
		{Name: "subnetpool", Collection: "subnetpools"},
		{Name: "port", Collection: "ports"},
	}, resources)
	assert.Equal(t, []apiversions.APIVersion{{ID: "v2.0", Status: "CURRENT"}}, versions)
	assert.Equal(t, http.StatusUnauthorized, anonymous)
	assert.Equal(t, http.StatusMethodNotAllowed, refused)
	assert.Contains(t, string(body), `"links":[{"href":"`+instance.URL+`/network/v2.0/networks","rel":"self"}]`)
}
