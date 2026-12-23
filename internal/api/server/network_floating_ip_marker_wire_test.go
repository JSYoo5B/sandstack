package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L1786-L1801
func TestFloatingIPListsIgnoreMissingAndPrivateMarkers(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	client := subnetListClient(t, provider)
	foreignClient := subnetListClient(t, authenticateSecond(t, instance))
	var owned []floatingips.FloatingIP
	for range 3 {
		item, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: "marker + metadata"}).Extract()
		require.NoError(t, err)
		owned = append(owned, *item)
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i].ID < owned[j].ID })
	foreign, err := floatingips.Create(t.Context(), foreignClient, floatingips.CreateOpts{FloatingNetworkID: externalNetworkID}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	read := func(query url.Values, want []floatingips.FloatingIP) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+query.Encode(), "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Items []floatingips.FloatingIP `json:"floatingips"`
			Links []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"floatingips_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Items)
		assert.Equal(t, want, page.Items)
		for _, link := range page.Links {
			parsed, err := url.Parse(link.Href)
			require.NoError(t, err)
			assert.Equal(t, query["description"], parsed.Query()["description"])
			assert.NotEqual(t, foreign.ID, parsed.Query().Get("marker"))
			assert.Equal(t, instance.URL+floatingIPsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		}
	}
	for _, reverse := range []bool{false, true} {
		query := url.Values{"limit": {"1"}, "description": {"marker + metadata", "not & present"}}
		want := owned[:1]
		if reverse {
			query.Set("page_reverse", "True")
			want = owned[2:]
		}
		read(query, want)
		for _, marker := range []string{missingNetworkMarker, foreign.ID} {
			query.Set("marker", marker)
			read(query, want)
		}
		query["id"] = []string{owned[0].ID, owned[2].ID}
		query.Set("marker", owned[1].ID)
		if reverse {
			read(query, owned[:1])
		} else {
			read(query, owned[2:])
		}
		query.Del("id")
		query.Set("limit", "0")
		query.Set("marker", foreign.ID)
		unpaged := slices.Clone(owned)
		if reverse {
			slices.Reverse(unpaged)
		}
		read(query, unpaged)
		query.Del("limit")
		read(query, unpaged)
	}
	// Detail visibility is independent of ignored list cursors.
	for _, id := range []string{foreign.ID, missingNetworkMarker} {
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"/"+id, "", auth)
		require.Equal(t, http.StatusNotFound, status, "%s", body)
		requireJSON(t, headers)
		assertPortNeutronError(t, body, "FloatingIPNotFound")
	}
}
