package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_groups.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/aggregates.py
func TestComputeAdminOnlyDefaultsByRoleWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := computeRoleToken(t, instance, projectID, "member")
	reader := computeRoleToken(t, instance, projectID, "reader")
	other := authenticateSecond(t, instance).Token()

	createGroup := `{"server_group":{"name":"g","policies":["affinity"]}}`
	for _, token := range []string{member, other} {
		status, _, body := computeCall(t, instance, token, http.MethodPost, "/os-server-groups", createGroup)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	status, _, body := computeCall(t, instance, admin, http.MethodPost, "/flavors",
		`{"flavor":{"id":"zero-disk","name":"zero-disk","ram":128,"vcpus":1,"disk":0}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, _, body = request(t, instance, http.MethodPost, networksPath,
		`{"network":{"name":"own-external","router:external":true}}`, map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var external struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &external))
	_, err := subnets.Create(t.Context(), clients.network, subnets.CreateOpts{
		NetworkID: external.Network.ID, CIDR: "10.30.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	attach := `{"interfaceAttachment":{"net_id":"` + external.Network.ID + `"}}`
	boot := `{"server":{"name":"z","imageRef":"` + fixtureImageID + `","flavorRef":"zero-disk",
		"networks":[{"uuid":"` + fixtureNetworkID + `"}]}}`
	images := `{"cache":[{"id":"` + fixtureImageID + `"}]}`

	resize := `{"resize":{"flavorRef":"zero-disk"}}`

	for _, test := range []struct {
		name, token      string
		groups           int
		external         int
		externalMessage  string
		zeroDisk         int
		zeroDiskMessage  string
		resize           int
		resizeMessage    string
		aggregateImages  int
		aggregateMessage string
	}{
		{
			name: "reader", token: reader, groups: 1,
			external:         http.StatusForbidden,
			externalMessage:  "Policy doesn't allow os_compute_api:os-attach-interfaces:create to be performed.",
			zeroDisk:         http.StatusForbidden,
			zeroDiskMessage:  "Policy doesn't allow os_compute_api:servers:create to be performed.",
			resize:           http.StatusForbidden,
			resizeMessage:    "Policy doesn't allow os_compute_api:servers:resize to be performed.",
			aggregateImages:  http.StatusForbidden,
			aggregateMessage: "Policy doesn't allow compute:aggregates:images to be performed.",
		},
		{
			name: "member", token: member, groups: 1,
			external:         http.StatusForbidden,
			externalMessage:  "It is not allowed to create an interface on external network " + external.Network.ID,
			zeroDisk:         http.StatusForbidden,
			zeroDiskMessage:  "Only volume-backed servers are allowed for flavors with zero disk.",
			resize:           http.StatusBadRequest,
			resizeMessage:    "Resize to zero disk flavor is not allowed.",
			aggregateImages:  http.StatusForbidden,
			aggregateMessage: "Policy doesn't allow compute:aggregates:images to be performed.",
		},
		{
			name: "admin", token: admin, groups: 2,
			external:         http.StatusOK,
			zeroDisk:         http.StatusAccepted,
			resize:           http.StatusBadRequest,
			resizeMessage:    "Resize to zero disk flavor is not allowed.",
			aggregateImages:  http.StatusNotFound,
			aggregateMessage: "Aggregate 999 could not be found.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := computeCall(t, instance, test.token, http.MethodGet,
				"/os-server-groups?all_projects=1", "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			var listed struct {
				ServerGroups []struct{} `json:"server_groups"`
			}
			require.NoError(t, json.Unmarshal(body, &listed))
			assert.Len(t, listed.ServerGroups, test.groups)

			for _, call := range []struct {
				path, body string
				status     int
				message    string
			}{
				{"/servers/" + serverID + "/os-interface", attach, test.external, test.externalMessage},
				{"/servers", boot, test.zeroDisk, test.zeroDiskMessage},
				{"/servers/" + serverID + "/action", resize, test.resize, test.resizeMessage},
				{"/os-aggregates/999/images", images, test.aggregateImages, test.aggregateMessage},
			} {
				status, _, body := request(t, instance, http.MethodPost, computePath+call.path, call.body,
					map[string]string{"X-Auth-Token": test.token, "X-OpenStack-Nova-API-Version": "2.81"})

				assert.Equal(t, call.status, status, "%s: %s", call.path, body)
				assert.Contains(t, string(body), call.message, call.path)
			}
		})
	}
}
