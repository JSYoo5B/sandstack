package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L1045-L1083
func TestSecurityGroupRulePaginationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := subnetListClient(t, provider)
	group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "paged rules"}).Extract()
	require.NoError(t, err)
	var fixture []rules.SecGroupRule
	for i := range 5 {
		rule, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: 1000 + i, PortRangeMax: 1000 + i,
		}).Extract()
		require.NoError(t, err)
		fixture = append(fixture, *rule)
	}
	sort.Slice(fixture, func(i, j int) bool { return fixture[i].ID < fixture[j].ID })
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	query := url.Values{"security_group_id": {group.ID}, "direction": {"ingress", "not & present"}, "limit": {"2"}}
	read := func(query url.Values, want ...rules.SecGroupRule) map[string]string {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, securityGroupRulesPath+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Rules []struct {
				ID      string `json:"id"`
				GroupID string `json:"security_group_id"`
				Belongs *bool  `json:"belongs_to_default_sg"`
			} `json:"security_group_rules"`
			Links []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"security_group_rules_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Rules)
		ids := make([]string, 0, len(page.Rules))
		for _, rule := range page.Rules {
			ids = append(ids, rule.ID)
			require.NotNil(t, rule.Belongs)
			assert.False(t, *rule.Belongs)
			assert.Equal(t, group.ID, rule.GroupID)
		}
		expected := make([]string, 0, len(want))
		for _, rule := range want {
			expected = append(expected, rule.ID)
		}
		assert.Equal(t, expected, ids)
		links := map[string]string{}
		for _, link := range page.Links {
			require.NotContains(t, links, link.Rel)
			links[link.Rel] = link.Href
		}
		if len(links) == 0 {
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &fields))
			assert.NotContains(t, fields, "security_group_rules_links")
		}
		return links
	}
	check := func(href, marker string, reverse bool) url.Values {
		t.Helper()
		require.NotEmpty(t, href)
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, instance.URL+securityGroupRulesPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	read(check(second["next"], fixture[3].ID, false), fixture[4])
	query.Set("marker", missingSecurityGroupMarker)
	read(query, fixture[:2]...)
	query.Set("page_reverse", "TrUe")
	read(query, fixture[3:]...)
	query.Del("page_reverse")
	query["id"] = []string{fixture[2].ID, fixture[3].ID, fixture[4].ID}
	query.Set("marker", fixture[1].ID)
	read(query, fixture[2:4]...)
	query.Set("page_reverse", "True")
	query.Set("marker", fixture[4].ID)
	read(query, fixture[2:4]...)
	query.Set("limit", "0")
	query.Set("marker", missingSecurityGroupMarker)
	read(query, fixture[4], fixture[3], fixture[2])
	query.Del("limit")
	read(query, fixture[4], fixture[3], fixture[2])
	query.Del("id")
	query.Set("security_group_id", missingSecurityGroupMarker)
	read(query)
	for _, invalid := range []string{"limit=-1", "limit=bad", "limit=1__0", "limit=-99999999999999999999"} {
		status, headers, body := request(t, instance, http.MethodGet, securityGroupRulesPath+"?"+invalid, "", auth)
		require.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		requireJSON(t, headers)
		assertPortNeutronError(t, body, "BadRequest")
	}
	_, _, body := request(t, instance, http.MethodGet, securityGroupRulesPath+"?limit=-0_5", "", auth)
	assert.Contains(t, string(body), "Limit must be an integer 0 or greater and not '-5'.")
}
