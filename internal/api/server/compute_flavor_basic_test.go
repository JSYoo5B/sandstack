package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsBasicNovaFlavorForServerCreation(t *testing.T) {
	instance := startServer(t, "")
	keepTwoFlavors(t, instance)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	var listed struct {
		Flavors []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"flavors"`
	}
	// Gophercloud v2.15.0 exposes ListDetail and uses ServiceClient.Get for this endpoint.
	_, err := clients.compute.Get(ctx, clients.compute.ServiceURL("flavors")+"?minRam=2048&minDisk=20", &listed, nil)

	require.NoError(t, err)
	require.Len(t, listed.Flavors, 1)
	choice := listed.Flavors[0]
	assert.Equal(t, "2", choice.ID)
	assert.Equal(t, "m1.small", choice.Name)
	flavor, err := flavors.Get(ctx, clients.compute, choice.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, choice.Name, flavor.Name)
	assert.Equal(t, 2048, flavor.RAM)
	assert.Equal(t, 20, flavor.Disk)
	_, err = subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.90.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "basic-flavor-choice", ImageRef: fixtureImageID, FlavorRef: choice.ID,
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	shown, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, choice.ID, shown.Flavor["id"])
	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())
}

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/flavors.py#L24-L41
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/flavors.py#L77-L80
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors.py#L212-L254
func TestNovaBasicFlavorListWire(t *testing.T) {
	const publicOrigin = "https://compute.example.test"
	instance := startServer(t, publicOrigin)
	keepTwoFlavors(t, instance)
	provider := authenticate(t, instance)
	projectID := tokenProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, projectPrefix := range []string{"", "/" + projectID} {
		t.Run("prefix "+projectPrefix, func(t *testing.T) {
			path := computePath + projectPrefix + "/flavors"
			basic := func(id, name string) string {
				return fmt.Sprintf(`{"id":%q,"name":%q,"links":[`+
					`{"rel":"self","href":%q},{"rel":"bookmark","href":%q}]}`,
					id, name, publicOrigin+computePath+projectPrefix+"/flavors/"+id,
					publicOrigin+"/compute"+projectPrefix+"/flavors/"+id)
			}
			tiny, small := basic("1", "m1.tiny"), basic("2", "m1.small")
			for _, tc := range []struct {
				name  string
				query string
				rows  []string
			}{
				{name: "unfiltered", rows: []string{tiny, small}},
				{name: "tiny inclusive", query: "?minRam=512&minDisk=1", rows: []string{tiny, small}},
				{name: "RAM excludes tiny", query: "?minRam=513", rows: []string{small}},
				{name: "disk excludes tiny", query: "?minDisk=2", rows: []string{small}},
				{name: "small inclusive", query: "?minRam=2048&minDisk=20", rows: []string{small}},
				{name: "AND rejects disk", query: "?minRam=2048&minDisk=21"},
				{name: "AND rejects RAM", query: "?minRam=2049&minDisk=20"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					status, headers, body := request(t, instance, http.MethodGet, path+tc.query, "", auth)

					require.Equal(t, http.StatusOK, status, "%s", body)
					requireJSON(t, headers)
					assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
					assert.Equal(t, "2.1", headers.Get("X-OpenStack-Nova-API-Version"))
					assert.JSONEq(t, `{"flavors":[`+strings.Join(tc.rows, ",")+`]}`, string(body))
				})
			}
			for _, query := range []string{"?minRam=512.5", "?minDisk=GiB", "?minRam=", "?minDisk",
				"?minDisk=%zz"} {
				status, headers, body := request(t, instance, http.MethodGet, path+query, "", auth)

				requireJSON(t, headers)
				assert.Equal(t, http.StatusBadRequest, status, "%s", body)
				assertBasicFlavorFault(t, body, "badRequest", http.StatusBadRequest)
			}
			for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
				status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)

				requireJSON(t, responseHeaders)
				assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
				assertBasicFlavorFault(t, body, "error", http.StatusUnauthorized)
			}
		})
	}
	status, _, body := request(t, instance, http.MethodGet, computePath+"/another-project/flavors", "", auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assertBasicFlavorFault(t, body, "badRequest", http.StatusBadRequest)
}

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/objects/flavor.py#L315-L326
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/context.py#L342-L358
func TestUnscopedNovaFlavorListAndDetailPermissions(t *testing.T) {
	instance := startServer(t, "")
	keepTwoFlavors(t, instance)
	scoped := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": unscoped.Token()}
	for _, suffix := range []string{"/flavors", "/flavors/detail"} {
		status, headers, body := request(t, instance, http.MethodGet, computePath+suffix, "", auth)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Flavors []map[string]json.RawMessage `json:"flavors"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.Len(t, listed.Flavors, 2)
		assert.JSONEq(t, `"1"`, string(listed.Flavors[0]["id"]))
		assert.JSONEq(t, `"2"`, string(listed.Flavors[1]["id"]))
		if suffix == "/flavors" {
			assert.Len(t, listed.Flavors[0], 3)
		} else {
			assert.JSONEq(t, `512`, string(listed.Flavors[0]["ram"]))
		}
	}
	status, headers, body := request(t, instance, http.MethodGet, computePath+"/flavors/1", "", auth)
	requireJSON(t, headers)
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	assertBasicFlavorFault(t, body, "forbidden", http.StatusForbidden)
	for _, suffix := range []string{"/flavors", "/flavors/detail", "/flavors/1"} {
		status, headers, body := request(t, instance, http.MethodGet,
			computePath+"/"+tokenProjectID(t, scoped)+suffix, "", auth)

		requireJSON(t, headers)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assertBasicFlavorFault(t, body, "badRequest", http.StatusBadRequest)
	}
}

// keepTwoFlavors deletes every flavor that the sandbox starts with except
// m1.tiny and m1.small.
func keepTwoFlavors(t *testing.T, instance *httptest.Server) {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	for _, id := range []string{"3", "4", "5", "c1", "d1", "d2", "d3", "d4"} {
		status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodDelete, "/flavors/"+id, "")
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}
}

// https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/nova
func TestSandboxStartsWithTheFlavorsOfDevStack(t *testing.T) {
	compute := newBootClients(t, startServer(t, "")).compute

	pages, err := flavors.ListDetail(compute, flavors.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)

	var got []string
	for _, flavor := range listed {
		assert.True(t, flavor.IsPublic, flavor.Name)
		got = append(got, fmt.Sprintf("%s %s %d/%d/%d", flavor.ID, flavor.Name, flavor.RAM, flavor.Disk, flavor.VCPUs))
	}
	assert.Equal(t, []string{
		"1 m1.tiny 512/1/1", "2 m1.small 2048/20/1", "3 m1.medium 4096/40/2", "4 m1.large 8192/80/4",
		"5 m1.xlarge 16384/160/8", "c1 cirros256 256/1/1", "d1 ds512M 512/5/1", "d2 ds1G 1024/10/1",
		"d3 ds2G 2048/10/2", "d4 ds4G 4096/20/4",
	}, got)
}

func assertBasicFlavorFault(t *testing.T, body []byte, kind string, status int) {
	t.Helper()
	var response map[string]struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	require.Contains(t, response, kind)
	assert.Equal(t, status, response[kind].Code)
	assert.NotEmpty(t, response[kind].Message)
}
