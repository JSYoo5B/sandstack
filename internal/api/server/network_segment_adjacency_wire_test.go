package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type wireAdjacencyAddresses struct {
	FixedIPs []struct {
		SubnetID string `json:"subnet_id"`
	} `json:"external_fixed_ips"`
}

func TestNetworkL2AdjacencyFollowsSegmentSubnetsWire(t *testing.T) {
	n := newRoutedNetwork(t)
	plain := n.create(t, "/v2.0/networks", `{"network":{"name":"plain"}}`)
	adjacent := func(id string) bool {
		status, body := n.send(t, http.MethodGet, networkPath+"/v2.0/networks/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var shown struct {
			Network struct {
				Adjacent bool `json:"l2_adjacency"`
			} `json:"network"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		return shown.Network.Adjacent
	}

	status, body := n.send(t, http.MethodPut, networkPath+"/v2.0/networks/"+plain,
		`{"network":{"l2_adjacency":false}}`)

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.False(t, adjacent(n.networkID))
	assert.True(t, adjacent(plain))
}

func TestRouterGatewayAndFloatingIPChooseSubnetsBySegmentWire(t *testing.T) {
	n := newRoutedNetwork(t)
	status, body := n.send(t, http.MethodPut, networkPath+"/v2.0/networks/"+n.networkID,
		`{"network":{"router:external":true}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	gateway := func(fixedIPs string) wireAdjacencyAddresses {
		status, body := n.send(t, http.MethodPost, networkPath+"/v2.0/routers",
			`{"router":{"external_gateway_info":{"network_id":"`+n.networkID+`"`+fixedIPs+`}}}`)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var created struct {
			Router struct {
				Gateway wireAdjacencyAddresses `json:"external_gateway_info"`
			} `json:"router"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		return created.Router.Gateway
	}

	unaddressed := gateway("")
	chosen := gateway(`,"external_fixed_ips":[{"subnet_id":"` + n.otherID + `"}]`)
	status, body = n.send(t, http.MethodPost, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+n.networkID+`"}}`)
	named, namedBody := n.send(t, http.MethodPost, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+n.networkID+`","subnet_id":"`+n.reachableID+`"}}`)

	assert.Empty(t, unaddressed.FixedIPs)
	require.Len(t, chosen.FixedIPs, 1)
	assert.Equal(t, n.otherID, chosen.FixedIPs[0].SubnetID)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "ExternalIpAddressExhausted")
	assert.Equal(t, http.StatusCreated, named, "%s", namedBody)
}

func TestNovaRefusesUnconnectedSegmentsWire(t *testing.T) {
	n := newRoutedNetwork(t)
	unreachable := n.create(t, "/v2.0/networks", `{"network":{"name":"unreachable","shared":true}}`)
	status, body := n.send(t, http.MethodGet, segmentsPath+"?network_id="+unreachable, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Segments []wireSegment `json:"segments"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Segments, 1)
	n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+unreachable+
		`","ip_version":4,"cidr":"10.3.0.0/24","segment_id":"`+listed.Segments[0].ID+`"}}`)
	plain := n.create(t, "/v2.0/networks", `{"network":{"name":"plain","shared":true}}`)
	n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+plain+`","ip_version":4,"cidr":"10.4.0.0/24"}}`)
	n.token, _ = primaryComputeToken(t, n.instance)
	stranded := n.port(t, http.MethodPost, "", `"fixed_ips":[{"subnet_id":"`+n.otherID+`"}]`, http.StatusCreated)
	boot := func(networks string) (string, string) {
		code, _, body := computeCall(t, n.instance, n.token, http.MethodPost, "/servers",
			`{"server":{"name":"routed","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":`+networks+`}}`)
		require.Equal(t, http.StatusAccepted, code, "%s", body)
		var created struct {
			Server struct {
				ID string `json:"id"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		code, _, body = computeCall(t, n.instance, n.token, http.MethodGet, "/servers/"+created.Server.ID, "")
		require.Equal(t, http.StatusOK, code, "%s", body)
		var shown struct {
			Server struct {
				Status string `json:"status"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		return created.Server.ID, shown.Server.Status
	}

	_, unconnected := boot(`[{"uuid":"` + unreachable + `"}]`)
	server, active := boot(`[{"uuid":"` + plain + `"}]`)
	require.Equal(t, "ACTIVE", active)
	code, _, attached := computeCall(t, n.instance, n.token, http.MethodPost, "/servers/"+server+"/os-interface",
		`{"interfaceAttachment":{"port_id":"`+stranded.Port.ID+`"}}`)

	assert.Equal(t, "ERROR", unconnected)
	assert.Equal(t, http.StatusBadRequest, code, "%s", attached)

	computeCall(t, n.instance, n.token, http.MethodPost, "/servers/"+server+"/os-interface",
		`{"interfaceAttachment":{"net_id":"`+unreachable+`"}}`)
	_, projectID := primaryComputeToken(t, n.instance)
	admin := computeRoleToken(t, n.instance, projectID, "admin")
	computeCall(t, n.instance, admin, http.MethodPost, "/servers/"+server+"/action",
		`{"os-resetState":{"state":"error"}}`)
	_, _, shown := computeCall(t, n.instance, n.token, http.MethodGet, "/servers/"+server, "")
	assert.Contains(t, string(shown), `"message":"Conflict"`)
}

func TestSegmentSubnetCreateStopsAtHostRouteLimitWire(t *testing.T) {
	n := newRoutedNetwork(t)
	routes := ""
	for i := range 20 {
		if i > 0 {
			routes += ","
		}
		routes += `{"destination":"192.168.` + strconv.Itoa(i) + `.0/24","nexthop":"10.3.0.1"}`
	}

	status, body := n.send(t, http.MethodPost, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+n.networkID+`","ip_version":4,"cidr":"10.3.0.0/24",`+
			`"segment_id":"`+n.reachable+`","host_routes":[`+routes+`]}}`)

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "HostRoutesExhausted")
}
