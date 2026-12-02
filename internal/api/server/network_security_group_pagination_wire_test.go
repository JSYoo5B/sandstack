package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const missingSecurityGroupMarker = "00000000-0000-0000-0000-000000000000"

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L165-L199
func TestSecurityGroupPaginationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := subnetListClient(t, provider)
	var fixture []groups.SecGroup
	for range 5 {
		group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "page + group", Description: "preserved rules"}).Extract()
		require.NoError(t, err)
		fixture = append(fixture, *group)
	}
	sort.Slice(fixture, func(i, j int) bool { return fixture[i].ID < fixture[j].ID })
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	query := url.Values{"name": {"page + group", "absent & group"}, "limit": {"2"}}
	read := func(query url.Values, want ...groups.SecGroup) map[string]string {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, securityGroupsPath+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Groups []groups.SecGroup `json:"security_groups"`
			Links  []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"security_groups_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Groups)
		assert.Equal(t, append([]groups.SecGroup{}, want...), page.Groups)
		links := map[string]string{}
		for _, link := range page.Links {
			require.NotContains(t, links, link.Rel)
			links[link.Rel] = link.Href
		}
		if len(links) == 0 {
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &fields))
			assert.NotContains(t, fields, "security_groups_links")
		}
		return links
	}
	check := func(href, marker string, reverse bool) url.Values {
		t.Helper()
		require.NotEmpty(t, href)
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, instance.URL+securityGroupsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if reverse {
			expected.Set("page_reverse", "True")
		} else {
			expected.Del("page_reverse")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed.Query()
	}
	first := read(query, fixture[:2]...)
	second := read(check(first["next"], fixture[1].ID, false), fixture[2:4]...)
	read(check(second["previous"], fixture[2].ID, true), fixture[:2]...)
	last := read(check(second["next"], fixture[3].ID, false), fixture[4])
	require.NotContains(t, last, "next")
	query.Set("marker", missingSecurityGroupMarker)
	read(query, fixture[:2]...)
	query.Set("page_reverse", "TrUe")
	read(query, fixture[3:]...)
	query.Del("page_reverse")
	query.Del("marker")
	query["id"] = []string{fixture[2].ID, fixture[3].ID, fixture[4].ID}
	query.Set("marker", fixture[1].ID)
	read(query, fixture[2:4]...)
	query.Set("page_reverse", "True")
	query.Set("marker", fixture[4].ID)
	read(query, fixture[2:4]...)
	query.Set("limit", "0")
	query.Set("marker", missingSecurityGroupMarker)
	read(query, fixture[2:]...)
	query.Del("limit")
	read(query, fixture[2:]...)
	query.Del("id")
	query.Set("name", "absent")
	read(query)
	for _, invalid := range []string{"limit=-1", "limit=bad", "limit=1&limit=2", "marker=a&marker=b", "page_reverse=true&page_reverse=false", "sort_key=unsupported&sort_dir=asc"} {
		status, headers, body := request(t, instance, http.MethodGet, securityGroupsPath+"?"+invalid, "", auth)
		require.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		requireJSON(t, headers)
		assertPortNeutronError(t, body, "BadRequest")
	}
	status, _, body := request(t, instance, http.MethodGet, securityGroupsPath+"?limit=1", "", nil)
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
}
