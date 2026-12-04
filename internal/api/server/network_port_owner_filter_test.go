package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersPortsByOwnerWithoutConsumingDetailFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	client, foreignClient := resources.service, foreignResources.service
	ctx := t.Context()
	const literal = "owner%2F+ description"
	first, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	spare, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Description: "spare",
	}).Extract()
	require.NoError(t, err)
	foreign, err := ports.Create(ctx, foreignClient, ports.CreateOpts{
		NetworkID: foreignResources.networkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	parentBaseline, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	assert.Equal(t, ownerID, first.ProjectID)
	assert.Equal(t, foreignID, foreign.ProjectID)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   ports.ListOpts
		want   []ports.Port
	}{
		{
			"project owner", client, ports.ListOpts{ProjectID: ownerID},
			[]ports.Port{*first, *spare},
		},
		{
			"tenant owner", client, ports.ListOpts{TenantID: ownerID},
			[]ports.Port{*first, *spare},
		},
		{
			"foreign project invisible", client, ports.ListOpts{ProjectID: foreignID},
			[]ports.Port{},
		},
		{
			"foreign tenant invisible", client, ports.ListOpts{TenantID: foreignID},
			[]ports.Port{},
		},
		{
			"aliases agree", client,
			ports.ListOpts{ProjectID: ownerID, TenantID: ownerID, Description: literal, NetworkID: resources.networkID},
			[]ports.Port{*first},
		},
		{
			"aliases disagree", client, ports.ListOpts{ProjectID: ownerID, TenantID: foreignID},
			[]ports.Port{},
		},
		{
			"second project owner", foreignClient, ports.ListOpts{ProjectID: foreignID},
			[]ports.Port{*foreign},
		},
		{
			"second tenant owner", foreignClient, ports.ListOpts{TenantID: foreignID},
			[]ports.Port{*foreign},
		},
		{
			"second cannot see first", foreignClient, ports.ListOpts{ProjectID: ownerID},
			[]ports.Port{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := ports.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := ports.ExtractPorts(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err = networks.Get(ctx, client, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parentBaseline, recovered)
}

func TestNeutronPortOwnerFiltersUseLiteralValuesAndProjectVisibility(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	client, foreignClient := resources.service, foreignResources.service
	ctx := t.Context()
	const literal = "owner%2F+ description"
	first, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	other, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, Description: "other",
	}).Extract()
	require.NoError(t, err)
	foreign, err := ports.Create(ctx, foreignClient, ports.CreateOpts{
		NetworkID: foreignResources.networkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := first.ProjectID, foreign.ProjectID
	mixed := []string{foreignID, ownerID}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []ports.Port
	}{
		{"project OR", url.Values{"project_id": mixed}, provider.Token(), []ports.Port{*first, *other}},
		{"tenant OR", url.Values{"tenant_id": mixed}, provider.Token(), []ports.Port{*first, *other}},
		{
			"alias intersection", url.Values{"project_id": mixed, "tenant_id": {ownerID}},
			provider.Token(), []ports.Port{*first, *other},
		},
		{
			"reverse alias intersection", url.Values{"project_id": {ownerID}, "tenant_id": mixed},
			provider.Token(), []ports.Port{*first, *other},
		},
		{
			"contradictory tenant", url.Values{"project_id": {ownerID}, "tenant_id": {foreignID}},
			provider.Token(), []ports.Port{},
		},
		{
			"contradictory project", url.Values{"project_id": {foreignID}, "tenant_id": {ownerID}},
			provider.Token(), []ports.Port{},
		},
		{
			"description and network", url.Values{
				"project_id": mixed, "tenant_id": {ownerID},
				"description": {literal}, "network_id": {resources.networkID},
			}, provider.Token(), []ports.Port{*first},
		},
		{
			"network mismatch", url.Values{"project_id": {ownerID}, "network_id": {foreignResources.networkID}},
			provider.Token(), []ports.Port{},
		},
		{
			"second visible intersection", url.Values{"project_id": mixed, "tenant_id": mixed},
			second.Token(), []ports.Port{*foreign},
		},
		{"second cannot select first", url.Values{"project_id": {ownerID}}, second.Token(), []ports.Port{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, portsPath+"?"+test.query.Encode(), "",
				map[string]string{"X-Auth-Token": test.token})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response struct {
				Ports []ports.Port `json:"ports"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotNil(t, response.Ports)
			assert.ElementsMatch(t, test.want, response.Ports)
		})
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		for _, value := range []string{
			"", "not-a-uuid", "literal%2F+ owner", strings.Repeat("한", 256),
			fmt.Sprintf("%%%02X%s", ownerID[0], ownerID[1:]),
		} {
			query := url.Values{key: {value}}
			status, headers, body := request(t, instance, http.MethodGet, portsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"ports":[]}`, string(body))
			query[key] = append(query[key], ownerID)
			status, _, body = request(t, instance, http.MethodGet, portsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var response struct {
				Ports []ports.Port `json:"ports"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.ElementsMatch(t, []ports.Port{*first, *other}, response.Ports)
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
			portsPath+"?project_id=not-a-uuid&tenant_id=", "", map[string]string{"X-Auth-Token": denied.token})
		require.Equal(t, denied.status, status, "%s", body)
	}
}

func TestNeutronPortOwnerFilterPaginationPreservesBothAliases(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	client, foreignClient := resources.service, foreignResources.service
	const literal = "paged owner%2F+ description"
	want := map[string]ports.Port{}
	for range 2 {
		created, err := ports.Create(t.Context(), client,
			ports.CreateOpts{NetworkID: resources.networkID, Description: literal}).Extract()
		require.NoError(t, err)
		want[created.ID] = *created
	}
	_, err := ports.Create(t.Context(), foreignClient,
		ports.CreateOpts{NetworkID: foreignResources.networkID, Description: literal}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	query := url.Values{
		"project_id":  {foreignID, "literal%2F+", "", ownerID},
		"tenant_id":   {ownerID, foreignID},
		"description": {literal}, "network_id": {resources.networkID}, "limit": {"1"},
	}
	type ownerPage struct {
		Ports []ports.Port   `json:"ports"`
		Links []portPageLink `json:"ports_links"`
	}
	read := func(rawQuery string) ownerPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, portsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page ownerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Ports, 1)
		for _, port := range page.Ports {
			require.Contains(t, want, port.ID)
			assert.Equal(t, want[port.ID], port)
			assert.Equal(t, ownerID, port.ProjectID)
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
		assert.Equal(t, instance.URL+portsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Ports[0].ID)
	secondPage := read(next.RawQuery)
	assert.NotEqual(t, first.Ports[0].ID, secondPage.Ports[0].ID)
	assert.Equal(t, want, map[string]ports.Port{
		first.Ports[0].ID: first.Ports[0], secondPage.Ports[0].ID: secondPage.Ports[0],
	})
	previous := link(secondPage, "previous", secondPage.Ports[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Ports, revisited.Ports)
}
