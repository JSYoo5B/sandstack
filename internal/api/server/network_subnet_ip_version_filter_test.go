package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L48-L53
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
func TestGophercloudFiltersSubnetIPVersionsWithoutConsumingParentFailure(t *testing.T) {
	f := createSubnetOwnerFixtures(t)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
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
		{"IPv4", f.client, subnets.ListOpts{IPVersion: 4}, []subnets.Subnet{f.first, f.spare, f.external}},
		{"IPv6", f.client, subnets.ListOpts{IPVersion: 6}, []subnets.Subnet{}},
		{
			"other selectors AND", f.client, subnets.ListOpts{
				IPVersion: 4, Description: f.first.Description, NetworkID: f.first.NetworkID,
				ProjectID: f.first.ProjectID, TenantID: f.first.ProjectID,
			}, []subnets.Subnet{f.first},
		},
		{"secondary IPv4", f.secondary, subnets.ListOpts{IPVersion: 4}, []subnets.Subnet{f.foreign, f.external}},
		{"unscoped IPv4", unscoped, subnets.ListOpts{IPVersion: 4}, []subnets.Subnet{f.external}},
		{"unscoped IPv6", unscoped, subnets.ListOpts{IPVersion: 6}, []subnets.Subnet{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := subnets.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := subnets.ExtractSubnets(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?ip_version=abc", "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"InvalidInput",`+
		`"message":"Invalid input for operation: 'abc' is not an integer.","detail":""}}`, string(body))
	_, err = networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L61-L76
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/exceptions/__init__.py#L402-L411
// SandStack's strict empty IP-version query rejection is part of its supported subset.
func TestNeutronSubnetIPVersionQueryConversionVisibilityAndPagination(t *testing.T) {
	f := createSubnetOwnerFixtures(t)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	read := func(t *testing.T, token string, query url.Values) ([]subnets.Subnet, []portPageLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Subnets []subnets.Subnet `json:"subnets"`
			Links   []portPageLink   `json:"subnets_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Subnets)
		return page.Subnets, page.Links
	}
	visible := []subnets.Subnet{f.first, f.spare, f.external}
	for _, literal := range []string{"4", "+004", " \t4\n", "４", "٠_٤", "0_4"} {
		listed, _ := read(t, f.primaryToken, url.Values{"ip_version": {literal}})
		assert.ElementsMatch(t, visible, listed, "%q", literal)
	}
	for _, literal := range []string{"6", "0", "5", "-1"} {
		listed, _ := read(t, f.primaryToken, url.Values{"ip_version": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, f.primaryToken, url.Values{"ip_version": {literal, "4"}})
		assert.ElementsMatch(t, visible, listed)
	}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []subnets.Subnet
	}{
		{
			"other selectors AND", url.Values{
				"ip_version": {"6", "+004"}, "project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"network_id": {f.first.NetworkID}, "description": {f.first.Description},
				"cidr": {f.first.CIDR}, "enable_dhcp": {"true"},
			}, f.primaryToken, []subnets.Subnet{f.first},
		},
		{
			"foreign private hidden", url.Values{"ip_version": {"4"}, "project_id": {f.foreign.ProjectID}},
			f.primaryToken, []subnets.Subnet{},
		},
		{"secondary visible", url.Values{"ip_version": {"4", "6"}}, f.secondaryToken, []subnets.Subnet{f.foreign, f.external}},
		{"unscoped visible", url.Values{"ip_version": {"6", "4"}}, unscoped.Token(), []subnets.Subnet{f.external}},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, invalid := range []string{"4.0", "abc", "0x4", ""} {
		for _, values := range [][]string{{invalid}, {"4", invalid}, {invalid, "4"}} {
			query := url.Values{"ip_version": values}
			status, headers, body := request(t, f.instance, http.MethodGet, subnetsPath+"?"+query.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"InvalidInput","message":%q,"detail":""}}`,
				"Invalid input for operation: '"+invalid+"' is not an integer."), string(body))
		}
	}
	query := url.Values{
		"ip_version": {"6", "+004", " \t4\n", "٠_٤"},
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
		assert.Equal(t, f.instance.URL+subnetsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	assert.ElementsMatch(t, []subnets.Subnet{f.foreign, f.external},
		append(append([]subnets.Subnet{}, first...), second...))
	revisited, _ := read(t, f.secondaryToken, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
}
