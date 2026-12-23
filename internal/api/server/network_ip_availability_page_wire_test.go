package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L245-L281
func TestNetworkIPAvailabilityPagesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const path = "/network/v2.0/network-ip-availabilities"
	type page struct {
		Items []struct {
			ID string `json:"network_id"`
		} `json:"network_ip_availabilities"`
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"network_ip_availabilities_links"`
	}
	read := func(query string) page {
		status, data := networkPolicySend(t, instance, http.MethodGet, path+query, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body page
		require.NoError(t, json.Unmarshal(data, &body))
		return body
	}
	all := read("")
	require.GreaterOrEqual(t, len(all.Items), 2)

	first := read("?limit=1")
	require.Len(t, first.Links, 2)
	next, err := url.Parse(first.Links[0].Href)
	require.NoError(t, err)
	second := read("?" + next.RawQuery)
	last := read("?limit=1&page_reverse=True")
	unknown := read("?limit=1&marker=absent")

	assert.Empty(t, all.Links)
	assert.Equal(t, all.Items[:1], first.Items)
	assert.Equal(t, "next", first.Links[0].Rel)
	assert.Equal(t, "previous", first.Links[1].Rel)
	assert.Equal(t, all.Items[1:2], second.Items)
	assert.Equal(t, all.Items[len(all.Items)-1:], last.Items)
	assert.Empty(t, unknown.Items)
}
