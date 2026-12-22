package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/multinic.py
func TestNovaFixedIPActions(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	call := func(method, path, content string, want int) []byte {
		t.Helper()
		status, _, body := computeCall(t, instance, member, method, path, content)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		return body
	}
	addresses := func() []string {
		t.Helper()
		var listed struct {
			Interfaces []struct {
				FixedIPs []struct {
					Address string `json:"ip_address"`
				} `json:"fixed_ips"`
			} `json:"interfaceAttachments"`
		}
		require.NoError(t, json.Unmarshal(call(http.MethodGet, server+"/os-interface", "", http.StatusOK), &listed))
		require.Len(t, listed.Interfaces, 1)
		found := []string{}
		for _, fixed := range listed.Interfaces[0].FixedIPs {
			found = append(found, fixed.Address)
		}
		return found
	}
	var attached struct {
		Interface struct {
			NetworkID string `json:"net_id"`
		} `json:"interfaceAttachment"`
	}
	auth := map[string]string{"X-Auth-Token": member}
	status, _, body := request(t, instance, http.MethodPost, "/network/v2.0/networks",
		`{"network":{"name":"multinic"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var network struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &network))
	status, _, body = request(t, instance, http.MethodPost, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+network.Network.ID+`","ip_version":4,"cidr":"192.0.2.0/24"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	require.NoError(t, json.Unmarshal(call(http.MethodPost, server+"/os-interface",
		`{"interfaceAttachment":{"net_id":"`+network.Network.ID+`"}}`, http.StatusOK), &attached))
	before := addresses()
	require.Len(t, before, 1)

	call(http.MethodPost, server+"/action",
		`{"addFixedIp":{"networkId":"`+attached.Interface.NetworkID+`"}}`, http.StatusAccepted)

	after := addresses()
	require.Len(t, after, 2)
	listed := string(call(http.MethodGet, server+"/ips", "", http.StatusOK))
	assert.Contains(t, listed, after[0])
	assert.Contains(t, listed, after[1])
	call(http.MethodPost, server+"/action", `{"removeFixedIp":{"address":"`+before[0]+`"}}`, http.StatusAccepted)
	assert.NotContains(t, addresses(), before[0])
	assert.Len(t, addresses(), 1)
	call(http.MethodPost, server+"/action", `{"addFixedIp":{"networkId":"absent"}}`, http.StatusAccepted)
	call(http.MethodPost, server+"/action", `{"removeFixedIp":{"address":"198.51.100.1"}}`, http.StatusAccepted)
	call(http.MethodPost, server+"/action", `{"removeFixedIp":{"address":"x"}}`, http.StatusBadRequest)
	call(http.MethodPost, "/servers/absent/action", `{"addFixedIp":{"networkId":"a"}}`, http.StatusNotFound)
}

func TestNovaFixedIPActionsEndAt244(t *testing.T) {
	call := hostAdminCall(t)

	status, body := call(http.MethodPost, "/servers/"+fixtureServerID+"/action", "2.44",
		`{"addFixedIp":{"networkId":"a"}}`)

	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
