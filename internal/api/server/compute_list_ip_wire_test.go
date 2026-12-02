package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3174-L3206
func TestNovaIPListsUseFixedAddressSubstringModeBeforeMarkers(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	clients := newBootClients(t, instance)
	secondPort, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	require.Len(t, secondPort.FixedIPs, 1)
	boot := func(name, portID string) string {
		t.Helper()
		item, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{Name: name, ImageRef: fixtureImageID, FlavorRef: "1", Networks: []servers.Network{{Port: portID}}}, nil).Extract()
		require.NoError(t, err)
		waitForServer(t, clients.compute, item.ID, "ACTIVE")
		return item.ID
	}
	a, b := boot("ip-wire-a", resources.portID), boot("ip-wire-b", secondPort.ID)
	unbound, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	require.Empty(t, unbound.DeviceID)
	require.Len(t, unbound.FixedIPs, 1)
	floating, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, mode := range []struct{ detailed, qualified bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		detailed := mode.detailed
		path := computePath
		if mode.qualified {
			path += "/" + routerProjectID(t, provider)
		}
		path += "/servers"
		if detailed {
			path += "/detail"
		}
		type pageBody struct {
			Servers []map[string]json.RawMessage `json:"servers"`
			Links   []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"servers_links"`
		}
		read := func(query url.Values, want ...string) pageBody {
			t.Helper()
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var page pageBody
			require.NoError(t, json.Unmarshal(body, &page))
			require.NotNil(t, page.Servers)
			ids := make([]string, 0, len(page.Servers))
			for _, fields := range page.Servers {
				var id string
				require.NoError(t, json.Unmarshal(fields["id"], &id))
				ids = append(ids, id)
				if detailed {
					assert.Contains(t, fields, "addresses")
					assert.Contains(t, fields, "image")
				} else {
					assert.Len(t, fields, 3)
					assert.NotContains(t, fields, "addresses")
				}
			}
			assert.Equal(t, append([]string{}, want...), ids)
			return page
		}
		for _, tc := range []struct {
			operand string
			want    []string
		}{
			{resources.fixedIP, []string{a}}, {secondPort.FixedIPs[0].IPAddress, []string{b}},
			{" \u00a0" + resources.fixedIP + "\u2003 ", []string{a}},
			{"%", []string{b, a}}, {"_", []string{b, a}}, {" \u00a0\u2003 ", []string{b, a}},
			{"^" + resources.fixedIP, []string{}}, {".*", []string{}}, {floating.FloatingIP, []string{}},
		} {
			query := url.Values{"ip": {tc.operand}, "name": {"^ip-wire-"}, "status": {"ACTIVE"}}
			read(query, tc.want...)
		}
		operand := " \u00a0%\u2003 "
		query := url.Values{"ip": {operand}, "name": {"^ip-wire-"}, "status": {"ACTIVE"}, "limit": {"1"}}
		first := read(query, b)
		require.Len(t, first.Links, 1)
		next, err := url.Parse(first.Links[0].Href)
		require.NoError(t, err)
		assert.Equal(t, path, next.Path)
		assert.Equal(t, operand, next.Query().Get("ip"))
		assert.Equal(t, "1", next.Query().Get("limit"))
		assert.Equal(t, b, next.Query().Get("marker"))
		read(next.Query(), a)
		query.Del("limit")
		query.Set("ip", floating.FloatingIP)
		query.Set("marker", missingNetworkMarker)
		read(query)
		// A matching unbound port contributes an empty device ID, so marker validation runs.
		query.Set("ip", unbound.FixedIPs[0].IPAddress)
		status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		query.Set("ip", resources.fixedIP)
		status, _, body = request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		for _, invalid := range []string{"ip=", "ip=%5B", "ip=a&ip=b", "ip=10%5C.20"} {
			status, _, body := request(t, instance, http.MethodGet, path+"?"+invalid, "", auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		}
	}
}
