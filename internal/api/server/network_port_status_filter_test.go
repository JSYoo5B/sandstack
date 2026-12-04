package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L102-L105
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersPortStatusWithoutConsumingParentDetailFailure(t *testing.T) {
	f := createPortStatusFixtures(t)
	parent, err := networks.Get(t.Context(), f.client, f.first.NetworkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name string
		opts ports.ListOpts
		want []ports.Port
	}{
		{"DOWN", ports.ListOpts{Status: "DOWN"}, []ports.Port{f.first, f.spare}},
		{"canonical port", ports.ListOpts{Status: "DOWN", ID: f.first.ID}, []ports.Port{f.first}},
		{"ACTIVE", ports.ListOpts{Status: "ACTIVE"}, []ports.Port{}},
		{"unknown", ports.ListOpts{Status: "unknown-status"}, []ports.Port{}},
		{"foreign owner", ports.ListOpts{Status: "DOWN", ProjectID: f.foreign.ProjectID}, []ports.Port{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := ports.List(f.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := ports.ExtractPorts(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err = networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	current, err := ports.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, current)
}

func TestNeutronPortStatusFiltersKeepLiteralQueriesAndPagination(t *testing.T) {
	f := createPortStatusFixtures(t)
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
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []ports.Port
	}{
		{"status OR", url.Values{"status": {"DOWN", "ACTIVE"}}, f.primaryToken, []ports.Port{f.first, f.spare}},
		{"second project", url.Values{"status": {"DOWN", "ACTIVE"}}, f.secondaryToken, []ports.Port{f.foreign}},
		{
			"other filters AND", url.Values{
				"status": {"ACTIVE", "DOWN"}, "project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"name": {f.first.Name}, "description": {f.first.Description}, "admin_state_up": {"true"},
				"network_id": {f.first.NetworkID}, "fixed_ips": {"ip_address=" + f.first.FixedIPs[0].IPAddress},
				"tags": {"selected"},
			}, f.primaryToken, []ports.Port{f.first},
		},
		{
			"foreign owner", url.Values{"status": {"DOWN", "ACTIVE"}, "project_id": {f.foreign.ProjectID}},
			f.primaryToken, []ports.Port{},
		},
		{
			"foreign network", url.Values{"status": {"DOWN"}, "network_id": {f.first.NetworkID}},
			f.secondaryToken, []ports.Port{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, literal := range []string{"", "unknown-status", "status%2F+", "%44OWN", strings.Repeat("한", 256)} {
		listed, _ := read(t, f.primaryToken, url.Values{"status": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, f.primaryToken, url.Values{"status": {literal, "DOWN"}})
		assert.ElementsMatch(t, []ports.Port{f.first, f.spare}, listed)
	}
	query := url.Values{
		"status":     {"ACTIVE", "DOWN", "", "status%2F+"},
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
	assert.ElementsMatch(t, []ports.Port{f.first, f.spare},
		append(append([]ports.Port{}, first...), second...))
	revisited, _ := read(t, f.primaryToken, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
}

type portStatusFixtures struct {
	instance                     *httptest.Server
	client                       *gophercloud.ServiceClient
	primaryToken, secondaryToken string
	first, spare, foreign        ports.Port
}

func createPortStatusFixtures(t *testing.T) portStatusFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	up, down := true, false
	create := func(client *gophercloud.ServiceClient, networkID, name, description string, enabled *bool) ports.Port {
		t.Helper()
		created, err := ports.Create(t.Context(), client, ports.CreateOpts{
			NetworkID: networkID, Name: name, Description: description, AdminStateUp: enabled,
		}).Extract()
		require.NoError(t, err)
		assert.Equal(t, "DOWN", created.Status)
		return *created
	}
	f := portStatusFixtures{
		instance: instance, client: resources.service,
		primaryToken: provider.Token(), secondaryToken: second.Token(),
		first: create(resources.service, resources.networkID, "status match", "status%2F+ description", &up),
		spare: create(resources.service, resources.networkID, "status spare", "spare", &down),
		foreign: create(foreignResources.service, foreignResources.networkID,
			"status match", "status%2F+ description", &up),
	}
	require.Len(t, f.first.FixedIPs, 1)
	require.NoError(t, attributestags.Add(t.Context(), f.client, "ports", f.first.ID, "selected").ExtractErr())
	first, err := ports.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	f.first = *first
	return f
}
