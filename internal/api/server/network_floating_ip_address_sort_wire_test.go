package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const missingFloatingIPSortMarker = "00000000-0000-0000-0000-000000000000"

// Native sorts append ID ascending after the requested address direction:
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestFloatingIPAddressSortingWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := subnetListClient(t, provider)
	var fixture []floatingips.FloatingIP
	for range 10 {
		item, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
			FloatingNetworkID: externalNetworkID, Description: "sorted address metadata",
		}).Extract()
		require.NoError(t, err)
		fixture = append(fixture, *item)
	}
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, direction := range []string{"asc", "desc"} {
		t.Run(direction, func(t *testing.T) {
			ordered := append([]floatingips.FloatingIP{}, fixture...)
			sort.Slice(ordered, func(i, j int) bool {
				if ordered[i].FloatingIP == ordered[j].FloatingIP {
					return ordered[i].ID < ordered[j].ID
				}
				if direction == "desc" {
					return ordered[i].FloatingIP > ordered[j].FloatingIP
				}
				return ordered[i].FloatingIP < ordered[j].FloatingIP
			})
			if direction == "asc" {
				assert.Equal(t, "203.0.113.10", ordered[0].FloatingIP)
				assert.Equal(t, "203.0.113.2", ordered[2].FloatingIP)
			}
			query := url.Values{"sort_key": {"", "floating_ip_address"}, "sort_dir": {"", direction}, "limit": {"2"}}
			for _, item := range fixture {
				query.Add("id", item.ID)
			}
			read := func(query url.Values, want ...floatingips.FloatingIP) map[string]string {
				t.Helper()
				status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+query.Encode(), "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				var page struct {
					FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
					Links       []struct {
						Rel  string `json:"rel"`
						Href string `json:"href"`
					} `json:"floatingips_links"`
				}
				require.NoError(t, json.Unmarshal(body, &page))
				var ids []string
				for _, item := range page.FloatingIPs {
					ids = append(ids, item.ID)
				}
				expected := make([]string, 0, len(want))
				for _, item := range want {
					expected = append(expected, item.ID)
				}
				assert.Equal(t, expected, append([]string{}, ids...))
				links := map[string]string{}
				for _, link := range page.Links {
					links[link.Rel] = link.Href
				}
				return links
			}
			check := func(href, marker string, reverse bool) url.Values {
				t.Helper()
				require.NotEmpty(t, href)
				parsed, err := url.Parse(href)
				require.NoError(t, err)
				assert.Equal(t, instance.URL+floatingIPsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
				expected, _ := url.ParseQuery(query.Encode())
				expected.Set("marker", marker)
				if reverse {
					expected.Set("page_reverse", "True")
				} else {
					expected.Del("page_reverse")
				}
				assert.Equal(t, expected, parsed.Query())
				return parsed.Query()
			}
			first := read(query, ordered[:2]...)
			secondQuery := check(first["next"], ordered[1].ID, false)
			second := read(secondQuery, ordered[2:4]...)
			previous := check(second["previous"], ordered[2].ID, true)
			read(previous, ordered[:2]...)
			third := check(second["next"], ordered[3].ID, false)
			read(third, ordered[4:6]...)
			// A visible marker anchors the full tuple even when excluded by the ID filter.
			excluded, _ := url.ParseQuery(query.Encode())
			excluded["id"] = []string{ordered[2].ID, ordered[3].ID, ordered[4].ID}
			excluded.Set("marker", ordered[1].ID)
			read(excluded, ordered[2:4]...)
			excluded.Set("page_reverse", "True")
			excluded.Set("marker", ordered[4].ID)
			read(excluded, ordered[2:4]...)
			query.Set("marker", missingFloatingIPSortMarker)
			read(query, ordered[:2]...)
			query.Set("limit", "0")
			query.Set("marker", missingFloatingIPSortMarker)
			read(query, ordered...)
		})
	}
	for _, invalid := range []string{"sort_key=name", "sort_dir=asc", "sort_key=id&sort_dir=asc", "sort_key=floating_ip_address&sort_dir=ASC", "sort_key=floating_ip_address&sort_dir=asc&sort_dir=desc", "sort_key=floating_ip_address&sort_key=floating_ip_address&sort_dir=asc&sort_dir=asc"} {
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+invalid, "", auth)
		require.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		requireJSON(t, headers)
		assertPortNeutronError(t, body, "BadRequest")
	}
}
