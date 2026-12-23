package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L361-L408
func TestSubnetSegmentAssociationRefusalsWire(t *testing.T) {
	n := newRoutedNetwork(t)
	plainID := n.create(t, "/v2.0/networks", `{"network":{"mtu":1442}}`)
	plain := n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+plainID+`","ip_version":4,"cidr":"10.4.0.0/24"}}`)
	n.create(t, "/v2.0/segments", `{"segment":{"network_id":"`+plainID+`","network_type":"geneve"}}`)
	emptyID := n.create(t, "/v2.0/networks", `{"network":{}}`)
	status, body := n.send(t, http.MethodGet, segmentsPath+"?network_id="+plainID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	own := listedIDs(t, body, "segments")[0]

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		kind                     string
	}{
		{"multiple segments", http.MethodPut, "/v2.0/subnets/" + plain,
			`{"subnet":{"segment_id":"` + own + `"}}`, http.StatusBadRequest,
			"NoUpdateSubnetWhenMultipleSegmentsOnNetwork"},
		{"other network", http.MethodPost, "/v2.0/subnets", `{"subnet":{"network_id":"` + emptyID +
			`","ip_version":4,"cidr":"10.5.0.0/24","segment_id":"` + own + `"}}`, http.StatusBadRequest,
			"NetworkIdsDontMatch"},
		{"vlan without an ID", http.MethodPost, "/v2.0/segments", `{"segment":{"network_id":"` + plainID +
			`","network_type":"vlan","physical_network":"public"}}`, http.StatusServiceUnavailable, "NoNetworkAvailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := n.send(t, test.method, networkPath+test.path, test.body)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Contains(t, string(body), `"type":"`+test.kind+`"`)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L585-L783
func TestPeerHostRoutesRevisionAndLimitWire(t *testing.T) {
	n := newRoutedNetwork(t)
	revision := func() (int, int) {
		status, body := n.send(t, http.MethodGet, subnetsPath+"/"+n.reachableID, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var shown struct {
			Subnet struct {
				Revision int               `json:"revision_number"`
				Routes   []json.RawMessage `json:"host_routes"`
			} `json:"subnet"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		return shown.Subnet.Revision, len(shown.Subnet.Routes)
	}
	routes := make([]string, 20)
	for i := range routes {
		routes[i] = `{"destination":"172.16.` + strconv.Itoa(i) + `.0/24","nexthop":"10.1.0.1"}`
	}

	raised, peers := revision()
	status, body := n.send(t, http.MethodPut, subnetsPath+"/"+n.reachableID,
		`{"subnet":{"host_routes":[`+strings.Join(routes, ",")+`]}}`)

	assert.Equal(t, 1, raised)
	assert.Equal(t, 1, peers)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, neutronError("HostRoutesExhausted", "Unable to complete operation for "+n.reachableID+
		". The number of host routes exceeds the limit 20."), string(body))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L151-L178
func TestSegmentAutoAddressSubnetStaysInUseWire(t *testing.T) {
	n := newRoutedNetwork(t)
	auto := n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+n.networkID+`","ip_version":6,`+
		`"cidr":"2001:db8::/64","ipv6_address_mode":"slaac","ipv6_ra_mode":"slaac","segment_id":"`+n.reachable+`"}}`)
	port := n.port(t, http.MethodPost, "", `"fixed_ips":[{"subnet_id":"`+auto+`"}]`, http.StatusCreated)
	require.Equal(t, []string{auto}, port.subnets())

	status, body := n.send(t, http.MethodDelete, subnetsPath+"/"+auto, "")

	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), `"type":"SubnetInUse"`)
}
