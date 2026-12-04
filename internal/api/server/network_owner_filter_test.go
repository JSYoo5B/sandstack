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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersNetworkOwnersWithinVisibleResources(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	enabled := true
	baseline, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+baseline.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   networks.ListOpts
		want   []networks.Network
	}{
		{"owner project", f.client, networks.ListOpts{ProjectID: f.first.ProjectID}, f.primaryOwned},
		{"owner tenant", f.client, networks.ListOpts{TenantID: f.first.ProjectID}, f.primaryOwned},
		{"foreign project hidden", f.client, networks.ListOpts{ProjectID: f.foreign.ProjectID}, []networks.Network{}},
		{"foreign tenant hidden", f.client, networks.ListOpts{TenantID: f.foreign.ProjectID}, []networks.Network{}},
		{
			"description name admin and status", f.client, networks.ListOpts{
				ProjectID: f.first.ProjectID, TenantID: f.first.ProjectID,
				Description: f.first.Description, Name: f.first.Name,
				AdminStateUp: &enabled, Status: f.first.Status,
			}, []networks.Network{f.first},
		},
		{"second own project", f.secondary, networks.ListOpts{ProjectID: f.foreign.ProjectID}, f.secondaryOwned},
		{"second own tenant", f.secondary, networks.ListOpts{TenantID: f.foreign.ProjectID}, f.secondaryOwned},
		{"second cannot see primary private", f.secondary, networks.ListOpts{ProjectID: f.first.ProjectID}, []networks.Network{}},
		{"visible external project", f.secondary, networks.ListOpts{ProjectID: f.external.ProjectID}, []networks.Network{f.external}},
		{"visible external tenant", f.secondary, networks.ListOpts{TenantID: f.external.ProjectID}, []networks.Network{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := networks.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := networks.ExtractNetworks(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err = networks.Get(t.Context(), f.client, baseline.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
}

func TestNeutronNetworkOwnerFiltersPreserveVisibilityAndLiteralValues(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	owner, foreign := f.first.ProjectID, f.foreign.ProjectID
	mixed := []string{foreign, owner, f.external.ProjectID}
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []networks.Network
	}{
		{"project OR", url.Values{"project_id": mixed}, f.primaryToken, f.primaryVisible},
		{"tenant OR", url.Values{"tenant_id": mixed}, f.primaryToken, f.primaryVisible},
		{
			"alias intersection", url.Values{"project_id": mixed, "tenant_id": {owner}},
			f.primaryToken, f.primaryOwned,
		},
		{
			"reverse intersection", url.Values{"project_id": {owner}, "tenant_id": mixed},
			f.primaryToken, f.primaryOwned,
		},
		{"contradictory tenant", url.Values{"project_id": {owner}, "tenant_id": {foreign}}, f.primaryToken, []networks.Network{}},
		{"contradictory project", url.Values{"project_id": {foreign}, "tenant_id": {owner}}, f.primaryToken, []networks.Network{}},
		{
			"description name admin and status", url.Values{
				"project_id": mixed, "tenant_id": {owner},
				"description": {f.first.Description}, "name": {f.first.Name},
				"admin_state_up": {"true"}, "status": {f.first.Status},
			}, f.primaryToken, []networks.Network{f.first},
		},
		{
			"second mixed visibility", url.Values{"project_id": mixed, "tenant_id": mixed},
			f.secondaryToken, f.secondaryVisible,
		},
		{"second primary owner", url.Values{"project_id": {owner}}, f.secondaryToken, []networks.Network{}},
		{"second external owner", url.Values{"tenant_id": {f.external.ProjectID}}, f.secondaryToken, []networks.Network{f.external}},
		{"unscoped primary owner", url.Values{"project_id": {owner}}, unscoped.Token(), []networks.Network{}},
		{"unscoped external owner", url.Values{"project_id": {f.external.ProjectID}}, unscoped.Token(), []networks.Network{f.external}},
		{"unscoped foreign owner", url.Values{"tenant_id": {foreign}}, unscoped.Token(), []networks.Network{}},
		{"unscoped mixed", url.Values{"project_id": mixed, "tenant_id": mixed}, unscoped.Token(), []networks.Network{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?"+test.query.Encode(), "",
				map[string]string{"X-Auth-Token": test.token})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response struct {
				Networks []networks.Network `json:"networks"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			require.NotNil(t, response.Networks)
			assert.ElementsMatch(t, test.want, response.Networks)
		})
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		for _, literal := range []string{
			"", "not-a-uuid", "literal%2F+ owner", strings.Repeat("한", 256),
			fmt.Sprintf("%%%02X%s", owner[0], owner[1:]),
		} {
			query := url.Values{key: {literal}}
			status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"networks":[]}`, string(body))
			query[key] = append(query[key], owner)
			status, _, body = request(t, f.instance, http.MethodGet, networksPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var response struct {
				Networks []networks.Network `json:"networks"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.ElementsMatch(t, f.primaryOwned, response.Networks)
		}
	}
	for _, token := range []string{"", "invalid-token"} {
		status, _, body := request(t, f.instance, http.MethodGet,
			networksPath+"?project_id=not-a-uuid&tenant_id=", "", map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
}

func TestNeutronNetworkOwnerPaginationRetainsVisibleExternalNetwork(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	owner, foreign, external := f.first.ProjectID, f.foreign.ProjectID, f.external.ProjectID
	want := map[string]networks.Network{f.foreign.ID: f.foreign, f.external.ID: f.external}
	query := url.Values{
		"project_id":  {owner, foreign, "literal%2F+", "", external},
		"tenant_id":   {external, owner, foreign},
		"description": {f.foreign.Description, f.external.Description},
		"name":        {f.foreign.Name, f.external.Name}, "limit": {"1"},
	}
	type ownerPage struct {
		Networks []networks.Network `json:"networks"`
		Links    []portPageLink     `json:"networks_links"`
	}
	read := func(rawQuery string) ownerPage {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": f.secondaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page ownerPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Networks, 1)
		for _, network := range page.Networks {
			require.Contains(t, want, network.ID)
			assert.Equal(t, want[network.ID], network)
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
		assert.Equal(t, f.instance.URL+networksPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Networks[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Networks[0].ID, second.Networks[0].ID)
	assert.Equal(t, want, map[string]networks.Network{
		first.Networks[0].ID: first.Networks[0], second.Networks[0].ID: second.Networks[0],
	})
	previous := link(second, "previous", second.Networks[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Networks, revisited.Networks)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?"+query.Encode(), "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var onlyExternal ownerPage
	require.NoError(t, json.Unmarshal(body, &onlyExternal))
	assert.Equal(t, []networks.Network{f.external}, onlyExternal.Networks)
	link(onlyExternal, "next", f.external.ID)
	link(onlyExternal, "previous", f.external.ID)
}

type networkOwnerFixtures struct {
	instance                     *httptest.Server
	client, secondary            *gophercloud.ServiceClient
	primaryToken, secondaryToken string

	first, spare, foreign, external  networks.Network
	primaryOwned, secondaryOwned     []networks.Network
	primaryVisible, secondaryVisible []networks.Network
}

func createNetworkOwnerFixtures(t *testing.T) networkOwnerFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	secondary, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	list := func(client *gophercloud.ServiceClient) []networks.Network {
		t.Helper()
		pages, err := networks.List(client, networks.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		return listed
	}
	initialPrimary, initialSecondary := list(client), list(secondary)
	up, down := true, false
	create := func(client *gophercloud.ServiceClient, name, description string, enabled *bool) networks.Network {
		t.Helper()
		created, err := networks.Create(t.Context(), client, networks.CreateOpts{
			Name: name, Description: description, AdminStateUp: enabled,
		}).Extract()
		require.NoError(t, err)
		return *created
	}
	f := networkOwnerFixtures{
		instance: instance, client: client, secondary: secondary,
		primaryToken: provider.Token(), secondaryToken: second.Token(),
		first:   create(client, "primary owner created", "owner%2F+ description", &up),
		spare:   create(client, "primary owner spare", "spare", &down),
		foreign: create(secondary, "secondary owner created", "owner%2F+ description", &up),
	}
	external, err := networks.Get(t.Context(), client, externalNetworkID).Extract()
	require.NoError(t, err)
	f.external = *external
	f.primaryVisible = append(initialPrimary, f.first, f.spare)
	f.secondaryVisible = append(initialSecondary, f.foreign)
	for _, network := range f.primaryVisible {
		if network.ProjectID == f.first.ProjectID {
			f.primaryOwned = append(f.primaryOwned, network)
		}
	}
	for _, network := range f.secondaryVisible {
		if network.ProjectID == f.foreign.ProjectID {
			f.secondaryOwned = append(f.secondaryOwned, network)
		}
	}
	return f
}
