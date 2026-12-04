package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L65-L70
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersRouterIDsWithoutChangingRouting(t *testing.T) {
	f := createRouterIDFixtures(t)
	portPages, err := ports.List(f.client, ports.ListOpts{DeviceID: f.first.ID}).AllPages(t.Context())
	require.NoError(t, err)
	attached, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)
	require.NotEmpty(t, attached)
	for _, test := range []struct {
		name, id string
		want     []routers.Router
	}{
		{"canonical", f.first.ID, []routers.Router{f.first}},
		{"missing", missingRouterMarker, []routers.Router{}},
		{"foreign", f.foreign.ID, []routers.Router{}},
		{"literal non UUID", "not-a-uuid", []routers.Router{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := routers.List(f.client, routers.ListOpts{ID: test.id}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := routers.ExtractRouters(pages)
			require.NoError(t, err)
			assert.Equal(t, len(test.want), len(listed))
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	current, err := routers.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, current)
	for _, port := range attached {
		current, err := ports.Get(t.Context(), f.client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
}

func TestNeutronRouterIDFiltersPreserveLiteralQueriesAndPagination(t *testing.T) {
	f := createRouterIDFixtures(t)
	auth := map[string]string{"X-Auth-Token": f.token}
	read := func(t *testing.T, query url.Values) ([]routers.Router, []portPageLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, routersPath+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Routers []routers.Router `json:"routers"`
			Links   []portPageLink   `json:"routers_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Routers)
		return page.Routers, page.Links
	}
	ids := []string{f.foreign.ID, f.first.ID, f.spare.ID, missingRouterMarker}
	for _, test := range []struct {
		name  string
		query url.Values
		want  []routers.Router
	}{
		{"repeated IDs", url.Values{"id": ids}, []routers.Router{f.first, f.spare}},
		{
			"other selectors AND", url.Values{
				"id": ids, "project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"name": {f.first.Name}, "description": {f.first.Description},
				"admin_state_up": {"true"}, "tags": {"selected"},
			}, []routers.Router{f.first},
		},
		{"contradictory owner", url.Values{"id": {f.first.ID}, "project_id": {f.foreign.ProjectID}}, []routers.Router{}},
		{"contradictory admin", url.Values{"id": {f.first.ID}, "admin_state_up": {"false"}}, []routers.Router{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, literal := range []string{
		"", "not-a-uuid", "literal%2F+ id", strings.Repeat("한", 256),
		fmt.Sprintf("%%%02X%s", f.first.ID[0], f.first.ID[1:]),
	} {
		listed, _ := read(t, url.Values{"id": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, url.Values{"id": {literal, f.first.ID}})
		assert.Equal(t, []routers.Router{f.first}, listed)
	}
	query := url.Values{
		"id":         append(append([]string{}, ids...), "", "literal%2F+ id"),
		"project_id": {f.foreign.ProjectID, f.first.ProjectID},
		"tenant_id":  {f.first.ProjectID, f.foreign.ProjectID}, "limit": {"1"},
	}
	checkLink := func(links []portPageLink, rel, marker string) url.Values {
		t.Helper()
		require.Len(t, links, 2)
		assert.Equal(t, "next", links[0].Rel)
		assert.Equal(t, "previous", links[1].Rel)
		href := links[0].Href
		if rel == "previous" {
			href = links[1].Href
		}
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL+routersPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed.Query()
	}

	first, links := read(t, query)
	require.Len(t, first, 1)
	second, links := read(t, checkLink(links, "next", first[0].ID))
	require.Len(t, second, 1)
	assert.ElementsMatch(t, []routers.Router{f.first, f.spare}, append(append([]routers.Router{}, first...), second...))
	revisited, _ := read(t, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
	current, err := routers.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, current)
}

type routerIDFixtures struct {
	instance              *httptest.Server
	client                *gophercloud.ServiceClient
	token                 string
	first, spare, foreign routers.Router
}

func createRouterIDFixtures(t *testing.T) routerIDFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createFloatingIPResources(t, provider)
	client, ctx := resources.service, t.Context()
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	description := "router ID%2F+ description"
	routes := []routers.Route{{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}}
	_, err = routers.Update(ctx, client, resources.routerID, routers.UpdateOpts{
		Name: "router ID filter", Description: &description, Routes: &routes,
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, attributestags.Add(ctx, client, "routers", resources.routerID, "selected").ExtractErr())
	first, err := routers.Get(ctx, client, resources.routerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, externalNetworkID, first.GatewayInfo.NetworkID)
	assert.Equal(t, routes, first.Routes)
	down := false
	spare, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: first.Name, Description: "spare", AdminStateUp: &down,
	}).Extract()
	require.NoError(t, err)
	foreign, err := routers.Create(ctx, foreignClient, routers.CreateOpts{Name: first.Name}).Extract()
	require.NoError(t, err)
	return routerIDFixtures{
		instance: instance, client: client, token: provider.Token(),
		first: *first, spare: *spare, foreign: *foreign,
	}
}
