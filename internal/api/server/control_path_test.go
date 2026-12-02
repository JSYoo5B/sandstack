package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These URLs are SandStack controls. ADRs 0008 and 0009 require deterministic
// control effects verified through the same real client path as the baseline.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedFixtureControlIDsPreserveTransientDetailLifecycle(t *testing.T) {
	rootTest := t
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients, ctx := newBootClients(t, instance), t.Context()
	resources := createFloatingIPResources(t, provider)
	floatingIP, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	snapshot, err := snapshots.Create(ctx, clients.volume, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "encoded control", Metadata: map[string]string{"saved": "value"},
	}).Extract()
	require.NoError(t, err)
	image := imageClients(t, provider)[0]
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	unauthorized := func(t *testing.T, method, path, kind string) {
		t.Helper()
		if kind != "duplicate" {
			headers := map[string]string{}
			if kind == "wrong" {
				headers["X-SandStack-Admin-Token"] = provider.Token()
			}
			status, _, body := request(t, instance, method, path, "", headers)
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
			return
		}
		req, err := http.NewRequestWithContext(ctx, method, instance.URL+path, nil)
		require.NoError(t, err)
		req.Header.Add("X-SandStack-Admin-Token", adminToken)
		req.Header.Add("X-SandStack-Admin-Token", adminToken)
		response, err := instance.Client().Do(req)
		require.NoError(t, err)
		body, readErr := io.ReadAll(response.Body)
		closeErr := response.Body.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", body)
	}
	for _, resource := range []struct {
		name, prefix, id string
		read             func() (any, error)
	}{
		{"server", "/compute/servers/", fixtureServerID, func() (any, error) {
			return servers.Get(ctx, clients.compute, fixtureServerID).Extract()
		}},
		{"network", "/network/networks/", resources.networkID, func() (any, error) {
			return networks.Get(ctx, resources.service, resources.networkID).Extract()
		}},
		{"floating IP", "/network/floatingips/", floatingIP.ID, func() (any, error) {
			return floatingips.Get(ctx, resources.service, floatingIP.ID).Extract()
		}},
		{"image", "/image/images/", fixtureImageID, func() (any, error) {
			return images.Get(ctx, image, fixtureImageID).Extract()
		}},
		{"volume", "/volume/volumes/", fixtureVolumeID, func() (any, error) {
			return volumes.Get(ctx, clients.volume, fixtureVolumeID).Extract()
		}},
		{"snapshot", "/volume/snapshots/", snapshot.ID, func() (any, error) {
			return snapshots.Get(ctx, clients.volume, snapshot.ID).Extract()
		}},
	} {
		t.Run(resource.name, func(t *testing.T) {
			canonical := "/_sandstack" + resource.prefix + resource.id + "/unavailable-detail"
			encoded := "/_sandstack" + resource.prefix + strings.Replace(resource.id, "-", "%2D", 1) + "/unavailable-detail"
			doubled := "/_sandstack" + resource.prefix + strings.Replace(resource.id, "-", "%252D", 1) + "/unavailable-detail"
			baseline, err := resource.read()
			require.NoError(t, err)
			for _, action := range []string{"arm", "cancel"} {
				t.Run(action, func(t *testing.T) {
					t.Cleanup(func() {
						status, _, body := request(rootTest, instance, http.MethodDelete, canonical, "", admin)
						assert.Equal(t, http.StatusNoContent, status, "%s", body)
					})
					if action == "cancel" {
						status, _, body := request(t, instance, http.MethodPut, canonical, "", admin)
						require.Equal(t, http.StatusNoContent, status, "%s", body)

						for range 2 {
							status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)
							require.Equal(t, http.StatusNoContent, status, "%s", body)
							assert.Empty(t, body)
						}
						retained, err := resource.read()
						require.NoError(t, err)
						assert.Equal(t, baseline, retained)
						return
					}
					for _, invalid := range []string{"missing", "wrong", "duplicate"} {
						unauthorized(t, http.MethodPut, encoded, invalid)
					}
					retained, err := resource.read()
					require.NoError(t, err)
					assert.Equal(t, baseline, retained)

					for range 2 {
						status, _, body := request(t, instance, http.MethodPut, encoded, "", admin)
						require.Equal(t, http.StatusNoContent, status, "%s", body)
						assert.Empty(t, body)
					}
					for _, invalid := range []string{"missing", "wrong", "duplicate"} {
						unauthorized(t, http.MethodDelete, encoded, invalid)
					}
					for _, method := range []string{http.MethodPut, http.MethodDelete} {
						status, _, body := request(t, instance, method, doubled, "", admin)
						require.Equal(t, http.StatusNotFound, status, "%s", body)
					}
					_, err = resource.read()
					require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
					recovered, err := resource.read()
					require.NoError(t, err)
					assert.Equal(t, baseline, recovered)
					repeated, err := resource.read()
					require.NoError(t, err)
					assert.Equal(t, baseline, repeated)
				})
			}
		})
	}
}
