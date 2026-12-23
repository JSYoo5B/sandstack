package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const availabilityZonesPath = networkPath + "/v2.0/availability_zones"

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/agents_db.py#L105-L177
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/agent/common.py#L143-L148
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/network_availability_zone.py#L31-L44
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/router_availability_zone.py#L32-L44
func TestGophercloudUsesNeutronAvailabilityZones(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	var listed struct {
		AvailabilityZones []struct {
			Name     string `json:"name"`
			Resource string `json:"resource"`
			State    string `json:"state"`
		} `json:"availability_zones"`
	}

	_, listErr := client.Get(ctx, client.ServiceURL("availability_zones"), &listed, nil)
	created, createErr := networks.Create(ctx, client, networks.CreateOpts{
		Name: "zoned", AvailabilityZoneHints: []string{"nova"},
	}).Extract()
	router, routerErr := routers.Create(ctx, client, routers.CreateOpts{
		Name: "zoned", AvailabilityZoneHints: []string{"nova"},
	}).Extract()
	_, unknownNetworkErr := networks.Create(ctx, client, networks.CreateOpts{
		Name: "unknown", AvailabilityZoneHints: []string{"zone-a"},
	}).Extract()
	_, unknownRouterErr := routers.Create(ctx, client, routers.CreateOpts{
		Name: "unknown", AvailabilityZoneHints: []string{"zone-a"},
	}).Extract()

	require.NoError(t, listErr)
	require.NoError(t, createErr)
	require.NoError(t, routerErr)
	require.Len(t, listed.AvailabilityZones, 2)
	assert.Equal(t, "nova", listed.AvailabilityZones[0].Name)
	assert.Equal(t, "network", listed.AvailabilityZones[0].Resource)
	assert.Equal(t, "available", listed.AvailabilityZones[0].State)
	assert.Equal(t, "router", listed.AvailabilityZones[1].Resource)
	assert.Equal(t, []string{"nova"}, created.AvailabilityZoneHints)
	assert.Equal(t, []string{"nova"}, router.AvailabilityZoneHints)
	shown, err := networks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{"nova"}, shown.AvailabilityZoneHints)
	assert.True(t, gophercloud.ResponseCodeIs(unknownNetworkErr, http.StatusNotFound), "%v", unknownNetworkErr)
	assert.True(t, gophercloud.ResponseCodeIs(unknownRouterErr, http.StatusNotFound), "%v", unknownRouterErr)
}

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/api/api_common.py#L95-L118
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/availability_zone/network.py#L24-L33
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/availability_zone/router.py#L30-L52
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/validators/availability_zone.py#L40-L48
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/exceptions/availability_zone.py#L18-L19
func TestNeutronAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	send := func(method, path, body string, want int) string {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, auth)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return string(data)
	}
	neutronError := func(kind, message string) string {
		return `{"NeutronError":{"type":"` + kind + `","message":"` + message + `","detail":""}}`
	}
	zone := func(resource string) string {
		return `{"name":"nova","resource":"` + resource + `","state":"available"}`
	}

	listed := send(http.MethodGet, availabilityZonesPath, "", http.StatusOK)
	routerZones := send(http.MethodGet, availabilityZonesPath+"?resource=router&state=available", "", http.StatusOK)
	noZones := send(http.MethodGet, availabilityZonesPath+"?name=zone-a", "", http.StatusOK)
	badFilter := send(http.MethodGet, availabilityZonesPath+"?agent_type=x&host=y", "", http.StatusBadRequest)
	selected := send(http.MethodGet, availabilityZonesPath+"?fields=name&fields=bogus", "", http.StatusOK)
	unpaged := send(http.MethodGet, availabilityZonesPath+"?sort_key=name&sort_dir=desc&limit=1&marker=x&page_reverse=true", "", http.StatusOK)
	unauthorized, _, _ := request(t, instance, http.MethodGet, availabilityZonesPath, "", nil)
	network := send(http.MethodPost, networksPath,
		`{"network":{"name":"zoned","availability_zone_hints":["nova"]}}`, http.StatusCreated)
	plain := send(http.MethodPost, networksPath, `{"network":{"name":"plain"}}`, http.StatusCreated)
	router := send(http.MethodPost, routersPath,
		`{"router":{"name":"zoned","availability_zone_hints":["nova"]}}`, http.StatusCreated)
	unknownNetwork := send(http.MethodPost, networksPath,
		`{"network":{"availability_zone_hints":["nova","zone-a"]}}`, http.StatusNotFound)
	unknownRouter := send(http.MethodPost, routersPath,
		`{"router":{"availability_zone_hints":["zone-b"]}}`, http.StatusNotFound)
	duplicate := send(http.MethodPost, networksPath,
		`{"network":{"availability_zone_hints":["nova","nova"]}}`, http.StatusBadRequest)
	notList := send(http.MethodPost, routersPath,
		`{"router":{"availability_zone_hints":"nova"}}`, http.StatusBadRequest)
	tooLong := send(http.MethodPost, networksPath,
		`{"network":{"availability_zone_hints":["`+strings.Repeat("a", 252)+`"]}}`, http.StatusBadRequest)
	notString := send(http.MethodPost, networksPath,
		`{"network":{"availability_zone_hints":[1]}}`, http.StatusBadRequest)
	networkID := resourceID(t, network, "network")
	routerID := resourceID(t, router, "router")
	updatedNetwork := send(http.MethodPut, networksPath+"/"+networkID,
		`{"network":{"availability_zone_hints":[]}}`, http.StatusBadRequest)
	updatedRouter := send(http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"availability_zone_hints":["nova"]}}`, http.StatusOK)
	missingUpdate := send(http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"availability_zone_hints":["zone-c"]}}`, http.StatusNotFound)

	assert.JSONEq(t, `{"availability_zones":[`+zone("network")+`,`+zone("router")+`]}`, listed)
	assert.JSONEq(t, `{"availability_zones":[`+zone("router")+`]}`, routerZones)
	assert.JSONEq(t, `{"availability_zones":[]}`, noZones)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"['agent_type', 'host'] is invalid attribute for filtering"), badFilter)
	assert.JSONEq(t, `{"availability_zones":[{"name":"nova"},{"name":"nova"}]}`, selected)
	assert.JSONEq(t, listed, unpaged)
	assert.Equal(t, http.StatusUnauthorized, unauthorized)
	assert.JSONEq(t, fmt.Sprintf(`{"network":{
		"id":%q,"name":"zoned","description":"","project_id":%q,"tenant_id":%q,"status":"ACTIVE",
		"admin_state_up":true,"shared":false,"router:external":false,"subnets":[],
		"port_security_enabled":true,"tags":[],
		"availability_zone_hints":["nova"],"availability_zones":["nova"],
		"ipv4_address_scope":null,"ipv6_address_scope":null,"is_default":false,"l2_adjacency":true,"mtu":1442,
		"qinq":false,"vlan_transparent":false,"qos_policy_id":null,"revision_number":1
	}}`, networkID, projectID, projectID), withoutTimestamps(t, network))
	assert.Contains(t, plain, `"availability_zone_hints":[],"availability_zones":[]`)
	assert.JSONEq(t, fmt.Sprintf(`{"router":{
		"id":%q,"name":"zoned","description":"","project_id":%q,"tenant_id":%q,
		"admin_state_up":true,"status":"ACTIVE","external_gateway_info":null,"routes":[],"tags":[],
		"availability_zone_hints":["nova"],"availability_zones":["nova"],
		"enable_default_route_bfd":false,"enable_default_route_ecmp":false,"enable_snat":true,
		"external_gateways":[],"flavor_id":null,"revision_number":1
	}}`, routerID, projectID, projectID), withoutTimestamps(t, router))
	assert.JSONEq(t, neutronError("AvailabilityZoneNotFound", "AvailabilityZone zone-a could not be found."),
		unknownNetwork)
	assert.JSONEq(t, neutronError("AvailabilityZoneNotFound", "AvailabilityZone zone-b could not be found."),
		unknownRouter)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Invalid input for availability_zone_hints. "+
		"Reason: Duplicate items in the list: 'nova'."), duplicate)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Invalid input for availability_zone_hints. "+
		"Reason: 'nova' is not a list."), notList)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Invalid input for availability_zone_hints. "+
		"Reason: '1' is not a valid string."), notString)
	assert.JSONEq(t, neutronError("InvalidInput",
		"Invalid input for operation: Too many availability_zone_hints specified."), tooLong)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Cannot update read-only attribute availability_zone_hints"), updatedNetwork)
	assert.Contains(t, updatedRouter, `"availability_zone_hints":["nova"]`)
	assert.JSONEq(t, neutronError("AvailabilityZoneNotFound", "AvailabilityZone zone-c could not be found."),
		missingUpdate)
	assert.Contains(t, send(http.MethodGet, networksPath+"/"+networkID, "", http.StatusOK),
		`"availability_zone_hints":["nova"],"availability_zones":["nova"]`)
	assert.Contains(t, send(http.MethodGet, routersPath+"?name=zoned", "", http.StatusOK),
		`"availability_zone_hints":["nova"],"availability_zones":["nova"]`)
}

func resourceID(t *testing.T, body, resource string) string {
	t.Helper()
	var envelope map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &envelope))
	require.NotEmpty(t, envelope[resource].ID)
	return envelope[resource].ID
}
