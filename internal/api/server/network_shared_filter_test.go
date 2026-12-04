package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L253-L288
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L72-L80
func TestGophercloudFiltersSharedNetworksWithoutConsumingDetailFailure(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
	unscoped := unscopedNetworkClient(t, f.instance.URL)
	shared, private, enabled := true, false, true
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+f.first.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   networks.ListOpts
		want   []networks.Network
	}{
		{"false primary visible", f.client, networks.ListOpts{Shared: &private}, f.primaryVisible},
		{"true primary empty", f.client, networks.ListOpts{Shared: &shared}, []networks.Network{}},
		{"false secondary visible", f.secondary, networks.ListOpts{Shared: &private}, f.secondaryVisible},
		{"true secondary empty", f.secondary, networks.ListOpts{Shared: &shared}, []networks.Network{}},
		{"false unscoped external", unscoped, networks.ListOpts{Shared: &private}, []networks.Network{f.external}},
		{"true unscoped empty", unscoped, networks.ListOpts{Shared: &shared}, []networks.Network{}},
		{
			"other selectors AND", f.client, networks.ListOpts{
				Shared: &private, ID: f.first.ID, ProjectID: f.first.ProjectID, TenantID: f.first.ProjectID,
				Name: f.first.Name, Description: f.first.Description, AdminStateUp: &enabled, Status: f.first.Status,
			}, []networks.Network{f.first},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := networks.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := networks.ExtractNetworks(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
			for _, network := range listed {
				assert.False(t, network.Shared)
			}
		})
	}
	status, headers, body := request(t, f.instance, http.MethodGet, networksPath+"?shared=true&shared=maybe", "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"InvalidInput",`+
		`"message":"Invalid input for operation: 'maybe' cannot be converted to boolean.","detail":""}}`, string(body))
	_, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, recovered)
}

// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L29-L42
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
func TestNeutronSharedNetworkFilterUsesFirstConvertedValueAndPreservesQueries(t *testing.T) {
	f := createNetworkOwnerFixtures(t)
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
	for _, literal := range []string{"0", "f", "FALSE", " off ", "n", "No", "\x1cfalse\x1f"} {
		listed, _ := read(t, f.primaryToken, url.Values{"shared": {literal}})
		assert.ElementsMatch(t, f.primaryVisible, listed)
	}
	for _, literal := range []string{"1", "t", "TRUE", " on ", "y", "Yes", "\x1ctrue\x1f"} {
		listed, _ := read(t, f.primaryToken, url.Values{"shared": {literal}})
		assert.Empty(t, listed)
	}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []networks.Network
	}{
		{"false then true", url.Values{"shared": {"false", "true"}}, f.primaryToken, f.primaryVisible},
		{"true then false", url.Values{"shared": {"true", "false"}}, f.primaryToken, []networks.Network{}},
		{"secondary false first", url.Values{"shared": {" off ", "YES"}}, f.secondaryToken, f.secondaryVisible},
		{"unscoped false first", url.Values{"shared": {"no", "on"}}, unscoped.Token(), []networks.Network{f.external}},
		{
			"other selectors AND", url.Values{
				"shared": {"false", "true"}, "id": {f.first.ID},
				"project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"name": {f.first.Name}, "description": {f.first.Description},
				"admin_state_up": {"true"}, "status": {f.first.Status},
			}, f.primaryToken, []networks.Network{f.first},
		},
		{
			"private owner hidden", url.Values{"shared": {"false"}, "project_id": {f.first.ProjectID}},
			f.secondaryToken, []networks.Network{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, invalid := range []string{"", "maybe", "\x1cmaybe\x1f"} {
		message, err := json.Marshal("Invalid input for operation: '" + invalid + "' cannot be converted to boolean.")
		require.NoError(t, err)
		expected := `{"NeutronError":{"type":"InvalidInput","message":` + string(message) + `,"detail":""}}`
		for _, values := range [][]string{{invalid}, {"false", invalid}, {"true", invalid}, {invalid, "false"}} {
			status, headers, body := request(t, f.instance, http.MethodGet,
				networksPath+"?"+url.Values{"shared": values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
		}
	}
	query := url.Values{
		"shared":     {" off ", "YeS", "\x1cfalse\x1f"},
		"name":       {f.foreign.Name, f.external.Name},
		"project_id": {f.first.ProjectID, f.foreign.ProjectID, f.external.ProjectID},
		"tenant_id":  {f.external.ProjectID, f.foreign.ProjectID}, "limit": {"1"},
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
}
