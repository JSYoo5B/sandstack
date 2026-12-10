package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/tag_creation.py#L23-L34
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L228-L246
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/services/tag/tag_plugin.py#L76-L90
func TestGophercloudAddsNeutronTagsInOneRequest(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := resources.service
	ctx := t.Context()
	capability, err := extensions.Get(ctx, client, "tag-creation").Extract()
	require.NoError(t, err)
	require.Equal(t, "tag-creation", capability.Alias)

	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "bulk-tags"}).Extract()
	require.NoError(t, err)
	floatingIP, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	for _, resource := range []struct {
		kind string
		id   string
	}{
		{"networks", resources.networkID},
		{"subnets", resources.subnetID},
		{"ports", resources.portID},
		{"routers", resources.routerID},
		{"security-groups", group.ID},
		{"floatingips", floatingIP.ID},
	} {
		t.Run(resource.kind, func(t *testing.T) {
			_, err := attributestags.ReplaceAll(ctx, client, resource.kind, resource.id,
				attributestags.ReplaceAllOpts{Tags: []string{"red"}}).Extract()
			require.NoError(t, err)
			url := client.ServiceURL(resource.kind, resource.id, "tags")
			for _, tags := range [][]string{{"green", "red", "blue"}, {"green", "red", "blue"}, {}} {
				var echoed struct {
					Tags []string `json:"tags"`
				}

				response, err := client.Post(ctx, url, map[string]any{"tags": tags}, &echoed,
					&gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})

				require.NoError(t, err)
				assert.Equal(t, http.StatusCreated, response.StatusCode)
				assert.Equal(t, tags, echoed.Tags)
				listed, err := attributestags.List(ctx, client, resource.kind, resource.id).Extract()
				require.NoError(t, err)
				assert.Equal(t, []string{"blue", "green", "red"}, listed)
			}
		})
	}

	pages, err := networks.List(client, networks.ListOpts{Tags: "green,red"}).AllPages(ctx)
	require.NoError(t, err)
	matched, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Equal(t, resources.networkID, matched[0].ID)
	assert.Equal(t, []string{"blue", "green", "red"}, matched[0].Tags)
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L228-L245
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/services/tag/tag_plugin.py#L76-L90
func TestNeutronBulkTagRequestLimitAndRemoval(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client := resources.service
	ctx := t.Context()
	url := client.ServiceURL("networks", resources.networkID, "tags")
	batch := func(start, count int) []string {
		tags := make([]string, count)
		for i := range tags {
			tags[i] = fmt.Sprintf("tag-%03d", start+i)
		}
		return tags
	}
	payload, err := json.Marshal(map[string]any{"tags": batch(0, 51)})
	require.NoError(t, err)

	status, headers, body := request(t, instance, http.MethodPost,
		networksPath+"/"+resources.networkID+"/tags", string(payload),
		map[string]string{"X-Auth-Token": provider.Token()})

	requireJSON(t, headers)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, `{"NeutronError":{"type":"BadRequest","message":`+
		`"Bad networks request: The number of tags exceed the per-resource limit of 50.","detail":""}}`, string(body))
	empty, err := attributestags.List(ctx, client, "networks", resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{}, empty)
	for _, start := range []int{0, 50} {
		var echoed struct {
			Tags []string `json:"tags"`
		}
		_, err := client.Post(ctx, url, map[string]any{"tags": batch(start, 50)}, &echoed,
			&gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})

		require.NoError(t, err)
		assert.Equal(t, batch(start, 50), echoed.Tags)
	}
	listed, err := attributestags.List(ctx, client, "networks", resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, batch(0, 100), listed)

	err = attributestags.Delete(ctx, client, "networks", resources.networkID, "tag-000").ExtractErr()

	require.NoError(t, err)
	remaining, err := attributestags.List(ctx, client, "networks", resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, batch(1, 99), remaining)
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L228-L245
func TestNeutronBulkTagsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := networksPath + "/" + resources.networkID + "/tags"
	errorBody := func(kind, message string) string {
		return fmt.Sprintf(`{"NeutronError":{"type":%q,"message":%q,"detail":""}}`, kind, message)
	}
	for _, tc := range []struct {
		name    string
		body    string
		message string
	}{
		{"duplicate tags", `{"tags":["red","red"]}`, "Duplicate items in the list: 'red'"},
		{"nonstring tag", `{"tags":["red",42]}`, "'42' is not a valid string"},
		{"missing tags", `{}`, "Invalid tags body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, path, tc.body, auth)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, errorBody("InvalidInput", "Invalid input for operation: "+tc.message+"."), string(body))
			listed, err := attributestags.List(t.Context(), resources.service, "networks", resources.networkID).Extract()
			require.NoError(t, err)
			assert.Equal(t, []string{}, listed)
		})
	}
	status, _, body := request(t, instance, http.MethodPost, path, `{"tags":["red"]}`, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)

	for _, tc := range []struct {
		name    string
		path    string
		status  int
		kind    string
		message string
	}{
		{
			name: "external network", path: networksPath + "/" + resources.externalNetworkID + "/tags",
			status: http.StatusForbidden, kind: "PolicyNotAuthorized",
			message: "rule:create_network:tags is disallowed by policy",
		},
		{
			name: "external subnet", path: subnetsPath + "/" + externalSubnetID + "/tags",
			status: http.StatusForbidden, kind: "PolicyNotAuthorized",
			message: "rule:create_subnet:tags is disallowed by policy",
		},
		{
			name: "unknown resource", path: networksPath + "/" + unknownTagResourceID + "/tags",
			status: http.StatusInternalServerError, kind: "HTTPInternalServerError",
			message: "Request Failed: internal server error while processing your request.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, tc.path, `{"tags":["red"]}`, auth)

			requireJSON(t, headers)
			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, errorBody(tc.kind, tc.message), string(body))
		})
	}

	payload := `{"tags":["blue","red"],"extra":{"echo":true}}`
	status, headers, body := request(t, instance, http.MethodPost, path, payload, auth)

	requireJSON(t, headers)
	assert.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, payload, string(body))
}
