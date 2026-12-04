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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersFloatingIPsByOwnerWithoutConsumingDetailFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	const literal = "owner%2F+ description"
	first, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	spare, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID, Description: "spare",
	}).Extract()
	require.NoError(t, err)
	foreign, err := floatingips.Create(ctx, foreignClient, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	assert.Equal(t, ownerID, first.ProjectID)
	assert.Equal(t, foreignID, foreign.ProjectID)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/floatingips/"+first.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   floatingips.ListOpts
		want   []floatingips.FloatingIP
	}{
		{
			"project owner", client, floatingips.ListOpts{ProjectID: ownerID},
			[]floatingips.FloatingIP{*first, *spare},
		},
		{
			"tenant owner", client, floatingips.ListOpts{TenantID: ownerID},
			[]floatingips.FloatingIP{*first, *spare},
		},
		{
			"foreign project invisible", client, floatingips.ListOpts{ProjectID: foreignID},
			[]floatingips.FloatingIP{},
		},
		{
			"foreign tenant invisible", client, floatingips.ListOpts{TenantID: foreignID},
			[]floatingips.FloatingIP{},
		},
		{
			"aliases agree", client,
			floatingips.ListOpts{ProjectID: ownerID, TenantID: ownerID, Description: literal, Status: "DOWN"},
			[]floatingips.FloatingIP{*first},
		},
		{
			"aliases disagree", client, floatingips.ListOpts{ProjectID: ownerID, TenantID: foreignID},
			[]floatingips.FloatingIP{},
		},
		{
			"second project owner", foreignClient, floatingips.ListOpts{ProjectID: foreignID},
			[]floatingips.FloatingIP{*foreign},
		},
		{
			"second tenant owner", foreignClient, floatingips.ListOpts{TenantID: foreignID},
			[]floatingips.FloatingIP{*foreign},
		},
		{
			"second cannot see first", foreignClient, floatingips.ListOpts{ProjectID: ownerID},
			[]floatingips.FloatingIP{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := floatingips.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := floatingips.ExtractFloatingIPs(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err = floatingips.Get(ctx, client, first.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := floatingips.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, recovered)
}

func TestNeutronFloatingIPOwnerFiltersUseLiteralValuesAndProjectVisibility(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	const literal = "owner%2F+ description"
	first, err := floatingips.Create(ctx, client, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: literal}).Extract()
	require.NoError(t, err)
	other, err := floatingips.Create(ctx, client, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: "other"}).Extract()
	require.NoError(t, err)
	foreign, err := floatingips.Create(ctx, foreignClient, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: literal}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := first.ProjectID, foreign.ProjectID
	mixed := []string{foreignID, ownerID}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []floatingips.FloatingIP
	}{
		{"project OR", url.Values{"project_id": mixed}, provider.Token(), []floatingips.FloatingIP{*first, *other}},
		{"tenant OR", url.Values{"tenant_id": mixed}, provider.Token(), []floatingips.FloatingIP{*first, *other}},
		{"alias intersection", url.Values{"project_id": mixed, "tenant_id": {ownerID}}, provider.Token(), []floatingips.FloatingIP{*first, *other}},
		{"reverse alias intersection", url.Values{"project_id": {ownerID}, "tenant_id": mixed}, provider.Token(), []floatingips.FloatingIP{*first, *other}},
		{"contradictory tenant", url.Values{"project_id": {ownerID}, "tenant_id": {foreignID}}, provider.Token(), []floatingips.FloatingIP{}},
		{"contradictory project", url.Values{"project_id": {foreignID}, "tenant_id": {ownerID}}, provider.Token(), []floatingips.FloatingIP{}},
		{"description and status", url.Values{"project_id": mixed, "tenant_id": {ownerID}, "description": {literal}, "status": {"DOWN"}}, provider.Token(), []floatingips.FloatingIP{*first}},
		{"status mismatch", url.Values{"project_id": {ownerID}, "status": {"ACTIVE"}}, provider.Token(), []floatingips.FloatingIP{}},
		{"second visible intersection", url.Values{"project_id": mixed, "tenant_id": mixed}, second.Token(), []floatingips.FloatingIP{*foreign}},
		{"second cannot select first", url.Values{"project_id": {ownerID}}, second.Token(), []floatingips.FloatingIP{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+test.query.Encode(), "",
				map[string]string{"X-Auth-Token": test.token})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response struct {
				FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotNil(t, response.FloatingIPs)
			assert.ElementsMatch(t, test.want, response.FloatingIPs)
		})
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		for _, value := range []string{"", "not-a-uuid", "literal%2F+ owner", strings.Repeat("한", 256), fmt.Sprintf("%%%02X%s", ownerID[0], ownerID[1:])} {
			query := url.Values{key: {value}}
			status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"floatingips":[]}`, string(body))
			query[key] = append(query[key], ownerID)
			status, _, body = request(t, instance, http.MethodGet, floatingIPsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var response struct {
				FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.ElementsMatch(t, []floatingips.FloatingIP{*first, *other}, response.FloatingIPs)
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
			floatingIPsPath+"?project_id=not-a-uuid&tenant_id=", "", map[string]string{"X-Auth-Token": denied.token})
		require.Equal(t, denied.status, status, "%s", body)
	}
}

func TestNeutronFloatingIPOwnerFilterPaginationPreservesBothAliases(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	foreignClient, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	const literal = "paged owner%2F+ description"
	want := map[string]floatingips.FloatingIP{}
	for range 2 {
		created, err := floatingips.Create(t.Context(), client,
			floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: literal}).Extract()
		require.NoError(t, err)
		want[created.ID] = *created
	}
	_, err = floatingips.Create(t.Context(), foreignClient,
		floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: literal}).Extract()
	require.NoError(t, err)
	ownerID, foreignID := tokenProjectID(t, provider), tokenProjectID(t, second)
	query := url.Values{
		"project_id":  {foreignID, "literal%2F+", "", ownerID},
		"tenant_id":   {ownerID, foreignID},
		"description": {literal}, "status": {"DOWN"}, "limit": {"1"},
	}
	type ownerPage struct {
		FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
		Links       []portPageLink           `json:"floatingips_links"`
	}
	read := func(rawQuery string) ownerPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page ownerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.FloatingIPs, 1)
		for _, floatingIP := range page.FloatingIPs {
			require.Contains(t, want, floatingIP.ID)
			assert.Equal(t, want[floatingIP.ID], floatingIP)
			assert.Equal(t, ownerID, floatingIP.ProjectID)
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
		assert.Equal(t, instance.URL+floatingIPsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.FloatingIPs[0].ID)
	secondPage := read(next.RawQuery)
	assert.NotEqual(t, first.FloatingIPs[0].ID, secondPage.FloatingIPs[0].ID)
	assert.Equal(t, want, map[string]floatingips.FloatingIP{
		first.FloatingIPs[0].ID: first.FloatingIPs[0], secondPage.FloatingIPs[0].ID: secondPage.FloatingIPs[0],
	})
	previous := link(secondPage, "previous", secondPage.FloatingIPs[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.FloatingIPs, revisited.FloatingIPs)
}
