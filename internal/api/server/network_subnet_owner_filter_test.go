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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersSubnetOwnersWithinVisibleResources(t *testing.T) {
	f := createSubnetOwnerFixtures(t)
	parent, err := networks.Get(t.Context(), f.client, f.first.NetworkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   subnets.ListOpts
		want   []subnets.Subnet
	}{
		{"owner project", f.client, subnets.ListOpts{ProjectID: f.first.ProjectID}, []subnets.Subnet{f.first, f.spare}},
		{"owner tenant", f.client, subnets.ListOpts{TenantID: f.first.ProjectID}, []subnets.Subnet{f.first, f.spare}},
		{"foreign project hidden", f.client, subnets.ListOpts{ProjectID: f.foreign.ProjectID}, []subnets.Subnet{}},
		{"foreign tenant hidden", f.client, subnets.ListOpts{TenantID: f.foreign.ProjectID}, []subnets.Subnet{}},
		{
			"description and network", f.client, subnets.ListOpts{
				ProjectID: f.first.ProjectID, TenantID: f.first.ProjectID,
				Description: f.first.Description, NetworkID: f.first.NetworkID,
			}, []subnets.Subnet{f.first},
		},
		{"second own project", f.secondary, subnets.ListOpts{ProjectID: f.foreign.ProjectID}, []subnets.Subnet{f.foreign}},
		{"second own tenant", f.secondary, subnets.ListOpts{TenantID: f.foreign.ProjectID}, []subnets.Subnet{f.foreign}},
		{"second cannot see primary private", f.secondary, subnets.ListOpts{ProjectID: f.first.ProjectID}, []subnets.Subnet{}},
		{"visible external project", f.secondary, subnets.ListOpts{ProjectID: f.external.ProjectID}, []subnets.Subnet{f.external}},
		{"visible external tenant", f.secondary, subnets.ListOpts{TenantID: f.external.ProjectID}, []subnets.Subnet{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := subnets.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := subnets.ExtractSubnets(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err = networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
}

func TestNeutronSubnetOwnerFiltersPreserveVisibilityAndLiteralValues(t *testing.T) {
	f := createSubnetOwnerFixtures(t)
	owner, foreign := f.first.ProjectID, f.foreign.ProjectID
	mixed := []string{foreign, owner, f.external.ProjectID}
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []subnets.Subnet
	}{
		{"project OR", url.Values{"project_id": mixed}, f.primaryToken, []subnets.Subnet{f.first, f.spare, f.external}},
		{"tenant OR", url.Values{"tenant_id": mixed}, f.primaryToken, []subnets.Subnet{f.first, f.spare, f.external}},
		{
			"alias intersection", url.Values{"project_id": mixed, "tenant_id": {owner}},
			f.primaryToken, []subnets.Subnet{f.first, f.spare},
		},
		{
			"reverse intersection", url.Values{"project_id": {owner}, "tenant_id": mixed},
			f.primaryToken, []subnets.Subnet{f.first, f.spare},
		},
		{"contradictory tenant", url.Values{"project_id": {owner}, "tenant_id": {foreign}}, f.primaryToken, []subnets.Subnet{}},
		{"contradictory project", url.Values{"project_id": {foreign}, "tenant_id": {owner}}, f.primaryToken, []subnets.Subnet{}},
		{
			"description and network", url.Values{
				"project_id": mixed, "tenant_id": {owner},
				"description": {f.first.Description}, "network_id": {f.first.NetworkID},
			}, f.primaryToken, []subnets.Subnet{f.first},
		},
		{
			"second mixed visibility", url.Values{"project_id": mixed, "tenant_id": mixed},
			f.secondaryToken, []subnets.Subnet{f.foreign, f.external},
		},
		{"second primary owner", url.Values{"project_id": {owner}}, f.secondaryToken, []subnets.Subnet{}},
		{"second external owner", url.Values{"tenant_id": {f.external.ProjectID}}, f.secondaryToken, []subnets.Subnet{f.external}},
		{"unscoped primary owner", url.Values{"project_id": {owner}}, unscoped.Token(), []subnets.Subnet{}},
		{"unscoped external owner", url.Values{"project_id": {f.external.ProjectID}}, unscoped.Token(), []subnets.Subnet{f.external}},
		{"unscoped foreign owner", url.Values{"tenant_id": {foreign}}, unscoped.Token(), []subnets.Subnet{}},
		{"unscoped mixed", url.Values{"project_id": mixed, "tenant_id": mixed}, unscoped.Token(), []subnets.Subnet{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+test.query.Encode(), "",
				map[string]string{"X-Auth-Token": test.token})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response struct {
				Subnets []subnets.Subnet `json:"subnets"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotNil(t, response.Subnets)
			assert.ElementsMatch(t, test.want, response.Subnets)
		})
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		for _, literal := range []string{
			"", "not-a-uuid", "literal%2F+ owner", strings.Repeat("한", 256),
			fmt.Sprintf("%%%02X%s", owner[0], owner[1:]),
		} {
			query := url.Values{key: {literal}}
			status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"subnets":[]}`, string(body))
			query[key] = append(query[key], owner)
			status, _, body = request(t, f.instance, http.MethodGet, subnetsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var response struct {
				Subnets []subnets.Subnet `json:"subnets"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.ElementsMatch(t, []subnets.Subnet{f.first, f.spare}, response.Subnets)
		}
	}
	for _, token := range []string{"", "invalid-token"} {
		status, _, body := request(t, f.instance, http.MethodGet,
			subnetsPath+"?project_id=not-a-uuid&tenant_id=", "", map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
}

func TestNeutronSubnetOwnerPaginationRetainsVisibleExternalSubnet(t *testing.T) {
	f := createSubnetOwnerFixtures(t)
	owner, foreign, external := f.first.ProjectID, f.foreign.ProjectID, f.external.ProjectID
	want := map[string]subnets.Subnet{f.foreign.ID: f.foreign, f.external.ID: f.external}
	query := url.Values{
		"project_id":  {owner, foreign, "literal%2F+", "", external},
		"tenant_id":   {external, owner, foreign},
		"description": {f.foreign.Description, f.external.Description}, "limit": {"1"},
	}
	type ownerPage struct {
		Subnets []subnets.Subnet `json:"subnets"`
		Links   []portPageLink   `json:"subnets_links"`
	}
	read := func(rawQuery string) ownerPage {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": f.secondaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page ownerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Subnets, 1)
		for _, subnet := range page.Subnets {
			require.Contains(t, want, subnet.ID)
			assert.Equal(t, want[subnet.ID], subnet)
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
		assert.Equal(t, f.instance.URL+subnetsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Subnets[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Subnets[0].ID, second.Subnets[0].ID)
	assert.Equal(t, want, map[string]subnets.Subnet{
		first.Subnets[0].ID: first.Subnets[0], second.Subnets[0].ID: second.Subnets[0],
	})
	previous := link(second, "previous", second.Subnets[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Subnets, revisited.Subnets)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+query.Encode(), "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var onlyExternal ownerPage
	require.NoError(t, json.Unmarshal(body, &onlyExternal))
	assert.Equal(t, []subnets.Subnet{f.external}, onlyExternal.Subnets)
	link(onlyExternal, "next", f.external.ID)
	link(onlyExternal, "previous", f.external.ID)
}

type subnetOwnerFixtures struct {
	instance                        *httptest.Server
	client, secondary               *gophercloud.ServiceClient
	primaryToken, secondaryToken    string
	first, spare, foreign, external subnets.Subnet
}

func createSubnetOwnerFixtures(t *testing.T) subnetOwnerFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	secondary, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(client *gophercloud.ServiceClient, cidr, description string, networkID string) subnets.Subnet {
		t.Helper()
		created, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
			NetworkID: networkID, CIDR: cidr, IPVersion: gophercloud.IPv4, Description: description,
		}).Extract()
		require.NoError(t, err)
		return *created
	}
	private, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "primary private"}).Extract()
	require.NoError(t, err)
	foreignNetwork, err := networks.Create(t.Context(), secondary, networks.CreateOpts{Name: "secondary private"}).Extract()
	require.NoError(t, err)
	external, err := subnets.Get(t.Context(), client, externalSubnetID).Extract()
	require.NoError(t, err)
	return subnetOwnerFixtures{
		instance: instance, client: client, secondary: secondary,
		primaryToken: provider.Token(), secondaryToken: second.Token(),
		first:    create(client, "10.111.0.0/24", "owner%2F+ description", private.ID),
		spare:    create(client, "10.112.0.0/24", "spare", private.ID),
		foreign:  create(secondary, "10.113.0.0/24", "owner%2F+ description", foreignNetwork.ID),
		external: *external,
	}
}
