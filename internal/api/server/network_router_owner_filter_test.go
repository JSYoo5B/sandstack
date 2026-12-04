package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersRoutersByOwnerWithoutChangingRouting(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createFloatingIPResources(t, provider)
	client := resources.service
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	const literal = "owner%2F+ description"
	description := literal
	routes := []routers.Route{{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}}
	first, err := routers.Update(ctx, client, resources.routerID, routers.UpdateOpts{
		Name: "owner router", Description: &description, Routes: &routes,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, externalNetworkID, first.GatewayInfo.NetworkID)
	assert.Equal(t, routes, first.Routes)
	portPages, err := ports.List(client, ports.ListOpts{DeviceID: first.ID}).AllPages(ctx)
	require.NoError(t, err)
	attachedPorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)
	require.NotEmpty(t, attachedPorts)
	up, down := true, false
	spare, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "owner router", Description: "spare", AdminStateUp: &down,
	}).Extract()
	require.NoError(t, err)
	foreign, err := routers.Create(ctx, foreignClient, routers.CreateOpts{
		Name: "foreign router", Description: literal,
	}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	assert.Equal(t, ownerID, first.ProjectID)
	assert.Equal(t, foreignID, foreign.ProjectID)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   routers.ListOpts
		want   []routers.Router
	}{
		{
			"project owner", client, routers.ListOpts{ProjectID: ownerID},
			[]routers.Router{*first, *spare},
		},
		{
			"tenant owner", client, routers.ListOpts{TenantID: ownerID},
			[]routers.Router{*first, *spare},
		},
		{
			"foreign project invisible", client, routers.ListOpts{ProjectID: foreignID},
			[]routers.Router{},
		},
		{
			"foreign tenant invisible", client, routers.ListOpts{TenantID: foreignID},
			[]routers.Router{},
		},
		{
			"aliases agree", client,
			routers.ListOpts{
				ProjectID: ownerID, TenantID: ownerID, Description: literal,
				Name: "owner router", AdminStateUp: &up,
			},
			[]routers.Router{*first},
		},
		{
			"aliases disagree", client, routers.ListOpts{ProjectID: ownerID, TenantID: foreignID},
			[]routers.Router{},
		},
		{
			"second project owner", foreignClient, routers.ListOpts{ProjectID: foreignID},
			[]routers.Router{*foreign},
		},
		{
			"second tenant owner", foreignClient, routers.ListOpts{TenantID: foreignID},
			[]routers.Router{*foreign},
		},
		{
			"second cannot see first", foreignClient, routers.ListOpts{ProjectID: ownerID},
			[]routers.Router{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := routers.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := routers.ExtractRouters(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	unchanged, err := routers.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, unchanged)
	for _, port := range attachedPorts {
		current, err := ports.Get(ctx, client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
}

func TestNeutronRouterOwnerFiltersUseLiteralValuesAndProjectVisibility(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	const literal = "owner%2F+ description"
	first, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "owner router", Description: literal,
	}).Extract()
	require.NoError(t, err)
	down := false
	other, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "owner router", Description: "other", AdminStateUp: &down,
	}).Extract()
	require.NoError(t, err)
	foreign, err := routers.Create(ctx, foreignClient, routers.CreateOpts{
		Name: "foreign router", Description: literal,
	}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := first.ProjectID, foreign.ProjectID
	mixed := []string{foreignID, ownerID}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []routers.Router
	}{
		{"project OR", url.Values{"project_id": mixed}, provider.Token(), []routers.Router{*first, *other}},
		{"tenant OR", url.Values{"tenant_id": mixed}, provider.Token(), []routers.Router{*first, *other}},
		{
			"alias intersection", url.Values{"project_id": mixed, "tenant_id": {ownerID}},
			provider.Token(), []routers.Router{*first, *other},
		},
		{
			"reverse alias intersection", url.Values{"project_id": {ownerID}, "tenant_id": mixed},
			provider.Token(), []routers.Router{*first, *other},
		},
		{
			"contradictory tenant", url.Values{"project_id": {ownerID}, "tenant_id": {foreignID}},
			provider.Token(), []routers.Router{},
		},
		{
			"contradictory project", url.Values{"project_id": {foreignID}, "tenant_id": {ownerID}},
			provider.Token(), []routers.Router{},
		},
		{
			"description name and admin", url.Values{
				"project_id": mixed, "tenant_id": {ownerID},
				"description": {literal}, "name": {"owner router"}, "admin_state_up": {"true"},
			}, provider.Token(), []routers.Router{*first},
		},
		{
			"name mismatch", url.Values{"project_id": {ownerID}, "name": {"foreign router"}},
			provider.Token(), []routers.Router{},
		},
		{
			"second visible intersection", url.Values{"project_id": mixed, "tenant_id": mixed},
			second.Token(), []routers.Router{*foreign},
		},
		{"second cannot select first", url.Values{"project_id": {ownerID}}, second.Token(), []routers.Router{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, routersPath+"?"+test.query.Encode(), "",
				map[string]string{"X-Auth-Token": test.token})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response struct {
				Routers []routers.Router `json:"routers"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotNil(t, response.Routers)
			assert.ElementsMatch(t, test.want, response.Routers)
		})
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		for _, value := range []string{
			"", "not-a-uuid", "literal%2F+ owner", strings.Repeat("한", 256),
			fmt.Sprintf("%%%02X%s", ownerID[0], ownerID[1:]),
		} {
			query := url.Values{key: {value}}
			status, headers, body := request(t, instance, http.MethodGet, routersPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"routers":[]}`, string(body))
			query[key] = append(query[key], ownerID)
			status, _, body = request(t, instance, http.MethodGet, routersPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var response struct {
				Routers []routers.Router `json:"routers"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.ElementsMatch(t, []routers.Router{*first, *other}, response.Routers)
		}
	}
	unscoped := unscopedNetworkClient(t, instance.URL)
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
		{unscoped.ProviderClient.Token(), http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet,
			routersPath+"?project_id=not-a-uuid&tenant_id=", "", map[string]string{"X-Auth-Token": denied.token})
		require.Equal(t, denied.status, status, "%s", body)
	}
}

func TestNeutronRouterOwnerFilterPaginationPreservesBothAliases(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	const literal = "paged owner%2F+ description"
	want := map[string]routers.Router{}
	for range 2 {
		created, err := routers.Create(t.Context(), client,
			routers.CreateOpts{Name: "owner router", Description: literal}).Extract()
		require.NoError(t, err)
		want[created.ID] = *created
	}
	_, err = routers.Create(t.Context(), foreignClient,
		routers.CreateOpts{Name: "owner router", Description: literal}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	query := url.Values{
		"project_id":  {foreignID, "literal%2F+", "", ownerID},
		"tenant_id":   {ownerID, foreignID},
		"description": {literal}, "name": {"owner router"}, "limit": {"1"},
	}
	type ownerPage struct {
		Routers []routers.Router `json:"routers"`
		Links   []portPageLink   `json:"routers_links"`
	}
	read := func(rawQuery string) ownerPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, routersPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page ownerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Routers, 1)
		for _, router := range page.Routers {
			require.Contains(t, want, router.ID)
			assert.Equal(t, want[router.ID], router)
			assert.Equal(t, ownerID, router.ProjectID)
		}
		return page
	}
	link := func(page ownerPage, rel, marker string) *url.URL {
		t.Helper()
		require.Len(t, page.Links, 2)
		assert.Equal(t, "next", page.Links[0].Rel)
		assert.Equal(t, "previous", page.Links[1].Rel)
		href := page.Links[0].Href
		if rel == "previous" {
			href = page.Links[1].Href
		}
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, instance.URL+routersPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed
	}

	first := read(query.Encode())
	next := link(first, "next", first.Routers[0].ID)
	secondPage := read(next.RawQuery)
	assert.NotEqual(t, first.Routers[0].ID, secondPage.Routers[0].ID)
	assert.Equal(t, want, map[string]routers.Router{
		first.Routers[0].ID: first.Routers[0], secondPage.Routers[0].ID: secondPage.Routers[0],
	})
	previous := link(secondPage, "previous", secondPage.Routers[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Routers, revisited.Routers)
}
