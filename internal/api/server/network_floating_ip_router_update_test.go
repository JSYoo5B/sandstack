package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type floatingIPRouterUpdateOpts struct {
	floatingips.UpdateOpts
	RouterID *string
}

func (opts floatingIPRouterUpdateOpts) ToFloatingIPUpdateMap() (map[string]any, error) {
	body, err := opts.UpdateOpts.ToFloatingIPUpdateMap()
	if err != nil {
		return nil, err
	}
	if opts.RouterID != nil {
		fields := body["floatingip"].(map[string]any)
		fields["router_id"] = nil
		if *opts.RouterID != "" {
			fields["router_id"] = *opts.RouterID
		}
	}
	return body, nil
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1412-L1492
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/tests/unit/extensions/test_l3.py#L3559-L3593
func TestGophercloudUpdatesFloatingIPHostingRouter(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	client := resources.service
	ctx := t.Context()
	selected, err := routers.Create(ctx, client, routers.CreateOpts{
		Name: "selected-gateway",
		GatewayInfo: &routers.GatewayInfo{
			NetworkID: resources.externalNetworkID,
		},
	}).Extract()
	require.NoError(t, err)
	created, err := floatingips.Create(ctx, client, floatingIPRouterCreateOpts{
		CreateOpts: floatingips.CreateOpts{FloatingNetworkID: resources.externalNetworkID},
		RouterID:   &resources.routerID,
	}).Extract()
	require.NoError(t, err)

	replaced, err := floatingips.Update(ctx, client, created.ID, floatingIPRouterUpdateOpts{
		RouterID: &selected.ID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, selected.ID, replaced.RouterID)
	assert.Empty(t, replaced.PortID)
	assert.Empty(t, replaced.FixedIP)
	assert.Equal(t, "DOWN", replaced.Status)

	empty := ""
	retained, err := floatingips.Update(ctx, client, created.ID, floatingIPRouterUpdateOpts{
		RouterID: &empty,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, selected.ID, retained.RouterID)
	assert.Empty(t, retained.PortID)

	associated, err := floatingips.Update(ctx, client, created.ID, floatingips.UpdateOpts{
		PortID: &resources.portID,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, associated.RouterID)
	assert.Equal(t, resources.portID, associated.PortID)
	assert.Equal(t, resources.fixedIP, associated.FixedIP)

	changed, err := floatingips.Update(ctx, client, created.ID, floatingIPRouterUpdateOpts{
		RouterID: &resources.routerID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, resources.routerID, changed.RouterID)
	assert.Equal(t, resources.portID, changed.PortID)
	assert.Equal(t, resources.fixedIP, changed.FixedIP)
	assert.Equal(t, "ACTIVE", changed.Status)

	for _, tc := range []struct {
		name string
		opts floatingIPRouterUpdateOpts
	}{
		{name: "null router", opts: floatingIPRouterUpdateOpts{RouterID: &empty}},
		{name: "omitted router", opts: floatingIPRouterUpdateOpts{
			UpdateOpts: floatingips.UpdateOpts{Description: &selected.Name},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := floatingips.Update(ctx, client, created.ID, floatingIPRouterUpdateOpts{
				RouterID: &selected.ID,
			}).Extract()
			require.NoError(t, err)

			automatic, err := floatingips.Update(ctx, client, created.ID, tc.opts).Extract()

			require.NoError(t, err)
			assert.Equal(t, resources.routerID, automatic.RouterID)
			assert.Equal(t, resources.portID, automatic.PortID)
			assert.Equal(t, resources.fixedIP, automatic.FixedIP)
		})
	}

	routerOnly, err := floatingips.Update(ctx, client, created.ID, floatingIPRouterUpdateOpts{
		UpdateOpts: floatingips.UpdateOpts{PortID: &empty},
		RouterID:   &selected.ID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, selected.ID, routerOnly.RouterID)
	assert.Empty(t, routerOnly.PortID)
	assert.Empty(t, routerOnly.FixedIP)
	assert.Equal(t, "ACTIVE", routerOnly.Status)
	read, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, read.RouterID)
	assert.Empty(t, read.PortID)
	assert.Equal(t, "DOWN", read.Status)
}

// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/floatingip_router_writable.py#L51-L61
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1345-L1359
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/floatingip.py#L153-L165
func TestFloatingIPHostingRouterUpdateWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	second := authenticateSecond(t, instance)
	foreignResources := createRouterInterfaceResources(t, second)
	client := resources.service
	ctx := t.Context()
	withoutGateway, err := routers.Create(ctx, client, routers.CreateOpts{Name: "no-gateway"}).Extract()
	require.NoError(t, err)
	created, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
		PortID:            resources.portID,
		Description:       "original",
	}).Extract()
	require.NoError(t, err)
	before, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := floatingIPsPath + "/" + created.ID
	errorBody := func(kind, message string) string {
		return fmt.Sprintf(`{"NeutronError":{"type":%q,"message":%q,"detail":""}}`, kind, message)
	}

	for _, tc := range []struct {
		name   string
		value  string
		status int
		kind   string
		text   string
	}{
		{
			name: "unknown router", value: fmt.Sprintf("%q", missingNetworkMarker),
			status: http.StatusNotFound, kind: "RouterNotFound",
			text: fmt.Sprintf("Router %s could not be found", missingNetworkMarker),
		},
		{
			name: "foreign router", value: fmt.Sprintf("%q", foreignResources.routerID),
			status: http.StatusNotFound, kind: "RouterNotFound",
			text: fmt.Sprintf("Router %s could not be found", foreignResources.routerID),
		},
		{
			name: "router without gateway", value: fmt.Sprintf("%q", withoutGateway.ID),
			status: http.StatusConflict, kind: "Conflict", text: "An unknown exception occurred.",
		},
		{
			name: "invalid UUID", value: `"not-a-uuid"`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: 'not-a-uuid' is not a valid UUID.",
		},
		{
			name: "empty string", value: `""`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: '' is not a valid UUID.",
		},
		{
			name: "number", value: `42`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: '42' is not a valid UUID.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"floatingip":{"router_id":%s,"description":"changed"}}`, tc.value)

			status, headers, body := request(t, instance, http.MethodPut, path, payload, auth)

			requireJSON(t, headers)
			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, errorBody(tc.kind, tc.text), string(body))
			after, err := floatingips.Get(ctx, client, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}

	payload := fmt.Sprintf(`{"floatingip":{"router_id":%q,"description":"changed"}}`, resources.routerID)
	status, headers, body := request(t, instance, http.MethodPut, path, payload,
		map[string]string{"X-Auth-Token": second.Token()})

	requireJSON(t, headers)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, errorBody("FloatingIPNotFound",
		fmt.Sprintf("Floating IP %s could not be found.", created.ID)), string(body))
	after, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, after)

	payload = fmt.Sprintf(`{"floatingip":{"router_id":%q,"port_id":null}}`, resources.routerID)
	status, headers, body = request(t, instance, http.MethodPut, path, payload, auth)

	requireJSON(t, headers)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var updated struct {
		FloatingIP map[string]json.RawMessage `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &updated))
	assert.JSONEq(t, fmt.Sprintf("%q", resources.routerID), string(updated.FloatingIP["router_id"]))
	assert.JSONEq(t, `null`, string(updated.FloatingIP["port_id"]))
	assert.JSONEq(t, `null`, string(updated.FloatingIP["fixed_ip_address"]))
	assert.JSONEq(t, `"ACTIVE"`, string(updated.FloatingIP["status"]))
	read, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.routerID, read.RouterID)
	assert.Empty(t, read.PortID)
	assert.Equal(t, "DOWN", read.Status)
}
