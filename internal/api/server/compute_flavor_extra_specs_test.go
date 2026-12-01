package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudDiscoversFlavorExtraSpecsBeforeServerCreation(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	for _, id := range []string{"1", "2"} {
		specs, err := flavors.ListExtraSpecs(ctx, clients.compute, id).Extract()

		require.NoError(t, err)
		assert.Equal(t, map[string]string{}, specs)
		_, err = flavors.GetExtraSpec(ctx, clients.compute, id, "hw:cpu_policy").Extract()
		require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	selected, err := flavors.Get(ctx, clients.compute, "2").Extract()
	require.NoError(t, err)
	assert.Equal(t, "m1.small", selected.Name)
	_, err = subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.92.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "extra-spec-discovery", ImageRef: fixtureImageID, FlavorRef: selected.ID,
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	shown, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, shown.Flavor["id"])
	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())
}

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors_extraspecs.py#L57-L66
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors_extraspecs.py#L115-L127
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/policies/flavor_extra_specs.py
func TestNovaFlavorExtraSpecsWireAndPermissions(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, provider)} {
		escapedFlavor := prefix + "/flavors/%31/os-extra_specs"
		status, headers, body := request(t, instance, http.MethodGet, escapedFlavor, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"extra_specs":{}}`, string(body))
		status, headers, body = request(t, instance, http.MethodGet, escapedFlavor+"/missing", "", auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Flavor 1 has no extra specs with key missing."}}`, string(body))
		for _, id := range []string{"1", "2"} {
			path := prefix + "/flavors/" + id + "/os-extra_specs"
			status, headers, body := request(t, instance, http.MethodGet, path, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"extra_specs":{}}`, string(body))
			assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "2.1", headers.Get("X-OpenStack-Nova-API-Version"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			status, _, body = request(t, instance, http.MethodGet, path+"?ignored=one&ignored=two", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, `{"extra_specs":{}}`, string(body))
			status, headers, body = request(t, instance, http.MethodGet,
				path+"/hw%3Acpu%2Bpolicy?ignored=one&ignored=two", "", auth)

			requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
			assert.JSONEq(t, fmt.Sprintf(`{"itemNotFound":{"code":404,"message":%q}}`,
				"Flavor "+id+" has no extra specs with key hw:cpu+policy."), string(body))
		}
		for _, suffix := range []string{"/flavors/missing/os-extra_specs", "/flavors/missing/os-extra_specs/missing"} {
			status, headers, body := request(t, instance, http.MethodGet, prefix+suffix, "", auth)

			requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
			assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Flavor missing could not be found."}}`, string(body))
		}
	}
	for _, suffix := range []string{
		"/flavors/1/os-extra_specs", "/flavors/1/os-extra_specs/missing",
		"/flavors/missing/os-extra_specs", "/flavors/missing/os-extra_specs/missing",
	} {
		for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
			status, responseHeaders, body := request(t, instance, http.MethodGet, computePath+suffix, "", headers)
			requireNovaFault(t, http.StatusUnauthorized, "unauthorized", status, responseHeaders, body)
		}
		status, headers, body := request(t, instance, http.MethodGet, computePath+suffix, "",
			map[string]string{"X-Auth-Token": unscoped.Token()})
		requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, body)
		status, headers, body = request(t, instance, http.MethodGet, computePath+"/another-project"+suffix, "", auth)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	}
}
