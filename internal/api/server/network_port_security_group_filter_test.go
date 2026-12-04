package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/plugins/ml2/plugin.py#L2603-L2621
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L393-L398
func TestGophercloudFiltersPortsByLiveSecurityGroupMembership(t *testing.T) {
	f := createPortSecurityGroupFilterFixtures(t)
	parent, err := networks.Get(t.Context(), f.client, f.a.NetworkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	list := func(t *testing.T, ids []string, want []ports.Port) {
		t.Helper()
		pages, err := ports.List(f.client, ports.ListOpts{SecurityGroups: ids}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	for _, test := range []struct {
		name string
		ids  []string
		want []ports.Port
	}{
		{"A", []string{f.groupA.ID}, []ports.Port{f.a, f.ab}},
		{"B", []string{f.groupB.ID}, []ports.Port{f.b, f.ab}},
		{"A or B once", []string{f.groupA.ID, f.groupB.ID}, []ports.Port{f.a, f.b, f.ab}},
		{"default group", f.defaultPort.SecurityGroups, []ports.Port{f.defaultPort}},
		{"foreign group hidden", f.foreign.SecurityGroups, []ports.Port{}},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.ids, test.want) })
	}
	remaining := []string{f.groupB.ID}
	updated, err := ports.Update(t.Context(), f.client, f.ab.ID, ports.UpdateOpts{SecurityGroups: &remaining}).Extract()
	require.NoError(t, err)
	want := f.ab
	want.SecurityGroups = remaining
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	for _, test := range []struct {
		name string
		ids  []string
		want []ports.Port
	}{
		{"A after removal", []string{f.groupA.ID}, []ports.Port{f.a}},
		{"B after removal", []string{f.groupB.ID}, []ports.Port{f.b, *updated}},
		{"OR after removal", []string{f.groupA.ID, f.groupB.ID}, []ports.Port{f.a, f.b, *updated}},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.ids, test.want) })
	}
	_, err = networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	for _, port := range []ports.Port{f.a, f.b, *updated, f.none, f.defaultPort} {
		current, err := ports.Get(t.Context(), f.client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
	for _, group := range []groups.SecGroup{f.groupA, f.groupB} {
		current, err := groups.Get(t.Context(), f.client, group.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &group, current)
	}
}

func TestNeutronPortSecurityGroupFiltersPreserveLiteralQueriesAndPagination(t *testing.T) {
	f := createPortSecurityGroupFilterFixtures(t)
	read := func(t *testing.T, token string, query url.Values) ([]ports.Port, []portPageLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, portsPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Ports []ports.Port   `json:"ports"`
			Links []portPageLink `json:"ports_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Ports)
		return page.Ports, page.Links
	}
	mixed := []string{f.groupA.ID, f.groupB.ID, f.groupA.ID, f.foreign.SecurityGroups[0]}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []ports.Port
	}{
		{"OR without duplicates", url.Values{"security_groups": mixed}, f.primaryToken, []ports.Port{f.a, f.b, f.ab}},
		{"secondary project", url.Values{"security_groups": mixed}, f.secondaryToken, []ports.Port{f.foreign}},
		{
			"other selectors AND", url.Values{
				"security_groups": mixed, "project_id": {f.ab.ProjectID}, "tenant_id": {f.ab.ProjectID},
				"id": {f.ab.ID}, "name": {f.ab.Name}, "status": {"DOWN"}, "admin_state_up": {"false"},
				"network_id": {f.ab.NetworkID}, "fixed_ips": {"ip_address=" + f.ab.FixedIPs[0].IPAddress},
				"tags": {"selected"},
			}, f.primaryToken, []ports.Port{f.ab},
		},
		{"foreign group hidden", url.Values{"security_groups": f.foreign.SecurityGroups}, f.primaryToken, []ports.Port{}},
		{"secondary cannot select A", url.Values{"security_groups": {f.groupA.ID}}, f.secondaryToken, []ports.Port{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, literal := range []string{
		"", missingNetworkMarker, "not-a-uuid", "literal%2F+ group", f.groupA.ID + "," + f.groupB.ID,
	} {
		listed, _ := read(t, f.primaryToken, url.Values{"security_groups": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, f.primaryToken, url.Values{"security_groups": {literal, f.groupA.ID}})
		assert.ElementsMatch(t, []ports.Port{f.a, f.ab}, listed)
	}
	query := url.Values{
		"security_groups": {f.groupA.ID, f.foreign.SecurityGroups[0], "literal%2F+ group", "", f.groupA.ID},
		"project_id":      {f.foreign.ProjectID, f.a.ProjectID}, "limit": {"1"},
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
		assert.Equal(t, f.instance.URL+portsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed.Query()
	}

	first, links := read(t, f.primaryToken, query)
	require.Len(t, first, 1)
	second, links := read(t, f.primaryToken, checkLink(links, "next", first[0].ID))
	require.Len(t, second, 1)
	assert.ElementsMatch(t, []ports.Port{f.a, f.ab},
		append(append([]ports.Port{}, first...), second...))
	revisited, _ := read(t, f.primaryToken, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
}

type portSecurityGroupFilterFixtures struct {
	instance                             *httptest.Server
	client                               *gophercloud.ServiceClient
	primaryToken, secondaryToken         string
	groupA, groupB                       groups.SecGroup
	a, b, ab, none, defaultPort, foreign ports.Port
}

func createPortSecurityGroupFilterFixtures(t *testing.T) portSecurityGroupFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	groupA, err := groups.Create(t.Context(), resources.service, groups.CreateOpts{Name: "group A"}).Extract()
	require.NoError(t, err)
	groupB, err := groups.Create(t.Context(), resources.service, groups.CreateOpts{Name: "group B"}).Extract()
	require.NoError(t, err)
	foreignGroup, err := groups.Create(t.Context(), foreignResources.service, groups.CreateOpts{Name: "foreign group"}).Extract()
	require.NoError(t, err)
	create := func(client *gophercloud.ServiceClient, networkID, name string, groupIDs *[]string, enabled bool) ports.Port {
		t.Helper()
		created, err := ports.Create(t.Context(), client, ports.CreateOpts{
			NetworkID: networkID, Name: name, SecurityGroups: groupIDs, AdminStateUp: &enabled,
		}).Extract()
		require.NoError(t, err)
		return *created
	}
	a, b := []string{groupA.ID}, []string{groupB.ID}
	both, none := []string{groupA.ID, groupB.ID}, []string{}
	foreign := []string{foreignGroup.ID}
	f := portSecurityGroupFilterFixtures{
		instance: instance, client: resources.service, primaryToken: provider.Token(), secondaryToken: second.Token(),
		groupA: *groupA, groupB: *groupB,
		a:           create(resources.service, resources.networkID, "port A", &a, true),
		b:           create(resources.service, resources.networkID, "port B", &b, true),
		ab:          create(resources.service, resources.networkID, "port AB", &both, false),
		none:        create(resources.service, resources.networkID, "no groups", &none, true),
		defaultPort: create(resources.service, resources.networkID, "default group", nil, true),
		foreign:     create(foreignResources.service, foreignResources.networkID, "foreign port", &foreign, true),
	}
	assert.Empty(t, f.none.SecurityGroups)
	require.Len(t, f.defaultPort.SecurityGroups, 1)
	assert.NotContains(t, []string{groupA.ID, groupB.ID}, f.defaultPort.SecurityGroups[0])
	require.Len(t, f.ab.FixedIPs, 1)
	require.NoError(t, attributestags.Add(t.Context(), f.client, "ports", f.ab.ID, "selected").ExtractErr())
	port, err := ports.Get(t.Context(), f.client, f.ab.ID).Extract()
	require.NoError(t, err)
	f.ab = *port
	return f
}
