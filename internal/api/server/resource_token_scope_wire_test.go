package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L1121-L1147
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/policies/keypairs.py#L24-L69
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/flavor.py#L314-L326
func TestUnscopedTokensFollowResourceServicePolicies(t *testing.T) {
	instance := startServer(t, "")
	provider, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	compute := &gophercloud.ServiceClient{ProviderClient: provider, Endpoint: instance.URL + computePath + "/"}
	const publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPfbZHqNH3dSz7Zq6M7nB6rC9yW4n1mT6v3pJpQd1o4x k"

	pages, err := keypairs.List(compute, nil).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := keypairs.ExtractKeyPairs(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)

	for _, test := range []struct {
		method, path, body string
		status             int
		message            string
	}{
		{http.MethodGet, computePath + "/extensions", "", http.StatusOK, ""},
		{http.MethodGet, computePath + "/os-availability-zone", "", http.StatusOK, ""},
		{http.MethodGet, computePath + "/flavors", "", http.StatusOK, ""},
		{http.MethodGet, computePath + "/os-quota-sets/any/defaults", "", http.StatusOK, ""},
		{http.MethodGet, computePath + "/flavors/1", "", http.StatusForbidden, `"Forbidden"`},
		{http.MethodGet, computePath + "/limits", "", http.StatusForbidden, `"Forbidden"`},
		{http.MethodPost, computePath + "/os-keypairs",
			`{"keypair":{"name":"unscoped","public_key":"` + publicKey + `"}}`, http.StatusForbidden, `"Forbidden"`},
		{http.MethodGet, computePath + "/servers", "", http.StatusForbidden,
			"os_compute_api:servers:index"},
		{http.MethodGet, imagePath + "/v2/schemas/image", "", http.StatusOK, ""},
		{http.MethodGet, imagesPath, "", http.StatusForbidden, "get_images"},
		{http.MethodGet, imagesPath + "/" + fixtureImageID, "", http.StatusNotFound, ""},
		{http.MethodGet, volumePath + "/extensions", "", http.StatusOK, ""},
		{http.MethodGet, volumePath + "/volumes", "", http.StatusForbidden, ""},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body,
			map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})

		assert.Equal(t, test.status, status, "%s %s: %s", test.method, test.path, body)
		assert.Contains(t, string(body), test.message, "%s %s", test.method, test.path)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/images.py
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/policy.py#L57-L79
func TestComputeImageProxyKeepsDomainScope(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domain := issueDomainRoleToken(t, instance, "proxy-domain-admin", adminRoleID)
	image := "/images/" + fixtureImageID

	listStatus, _, list := computeCall(t, instance, domain, http.MethodGet, "/images", "")
	showStatus, _, shown := computeCall(t, instance, domain, http.MethodGet, image, "")
	deleteStatus, _, deleted := computeCall(t, instance, domain, http.MethodDelete, image, "")
	keptStatus, _, kept := computeCall(t, instance, admin, http.MethodGet, image, "")

	assert.Equal(t, http.StatusForbidden, listStatus, "%s", list)
	assert.Equal(t, http.StatusNotFound, showStatus, "%s", shown)
	assert.Equal(t, http.StatusNotFound, deleteStatus, "%s", deleted)
	require.Equal(t, http.StatusOK, keptStatus, "%s", kept)
}
