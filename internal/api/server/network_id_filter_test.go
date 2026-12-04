package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudFiltersNetworkIDsWithinProjectVisibility(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+f.first.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		id     string
		want   []networks.Network
	}{
		{"canonical private", f.client, f.first.ID, []networks.Network{f.first}},
		{"missing", f.client, missingNetworkMarker, []networks.Network{}},
		{"foreign private", f.client, f.foreign.ID, []networks.Network{}},
		{"external", f.client, f.external.ID, []networks.Network{f.external}},
		{"literal non UUID", f.client, "not-a-uuid", []networks.Network{}},
		{"secondary own private", f.secondary, f.foreign.ID, []networks.Network{f.foreign}},
		{"secondary primary private", f.secondary, f.first.ID, []networks.Network{}},
		{"secondary external", f.secondary, f.external.ID, []networks.Network{f.external}},
		{"unscoped private", unscoped, f.first.ID, []networks.Network{}},
		{"unscoped external", unscoped, f.external.ID, []networks.Network{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := networks.List(test.client, networks.ListOpts{ID: test.id}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := networks.ExtractNetworks(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, recovered)
}

func TestNeutronNetworkIDFiltersPreserveVisibilityLiteralQueriesAndPagination(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	require.NoError(t, attributestags.Add(t.Context(), f.client, "networks", f.first.ID, "selected").ExtractErr())
	firstTagged, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	f.first = *firstTagged
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	read := func(t *testing.T, token string, query url.Values) ([]networks.Network, []portPageLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Networks []networks.Network `json:"networks"`
			Links    []portPageLink     `json:"networks_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Networks)
		return page.Networks, page.Links
	}
	ids := []string{f.foreign.ID, f.first.ID, f.spare.ID, f.external.ID, missingNetworkMarker}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []networks.Network
	}{
		{
			"repeated IDs", url.Values{"id": ids}, f.primaryToken,
			[]networks.Network{f.first, f.spare, f.external},
		},
		{
			"secondary visible IDs", url.Values{"id": ids}, f.secondaryToken,
			[]networks.Network{f.foreign, f.external},
		},
		{"unscoped visible IDs", url.Values{"id": ids}, unscoped.Token(), []networks.Network{f.external}},
		{
			"other selectors AND", url.Values{
				"id": ids, "project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"name": {f.first.Name}, "description": {f.first.Description},
				"admin_state_up": {"true"}, "status": {f.first.Status}, "tags": {"selected"},
			}, f.primaryToken, []networks.Network{f.first},
		},
		{
			"contradictory owner", url.Values{"id": {f.first.ID}, "project_id": {f.foreign.ProjectID}},
			f.primaryToken, []networks.Network{},
		},
		{
			"contradictory admin", url.Values{"id": {f.first.ID}, "admin_state_up": {"false"}},
			f.primaryToken, []networks.Network{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, literal := range []string{
		"", "not-a-uuid", "literal%2F+ id", strings.Repeat("한", 256),
		fmt.Sprintf("%%%02X%s", f.first.ID[0], f.first.ID[1:]),
	} {
		listed, _ := read(t, f.primaryToken, url.Values{"id": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, f.primaryToken, url.Values{"id": {literal, f.first.ID}})
		assert.Equal(t, []networks.Network{f.first}, listed)
	}
	query := url.Values{
		"id":         append(append([]string{}, ids...), "", "literal%2F+ id"),
		"project_id": {f.first.ProjectID, f.foreign.ProjectID, f.external.ProjectID},
		"tenant_id":  {f.external.ProjectID, f.first.ProjectID, f.foreign.ProjectID}, "limit": {"1"},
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
		assert.Equal(t, f.instance.URL+networksPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed.Query()
	}

	first, links := read(t, f.secondaryToken, query)
	require.Len(t, first, 1)
	second, links := read(t, f.secondaryToken, checkLink(links, "next", first[0].ID))
	require.Len(t, second, 1)
	assert.ElementsMatch(t, []networks.Network{f.foreign, f.external},
		append(append([]networks.Network{}, first...), second...))
	revisited, _ := read(t, f.secondaryToken, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
	for _, token := range []string{"", "invalid-token"} {
		status, _, body := request(t, f.instance, http.MethodGet, networksPath+"?id=not-a-uuid", "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
}
