package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type floatingIPRouterCreateOpts struct {
	floatingips.CreateOpts
	RouterID *string `json:"router_id,omitempty"`
}

func (opts floatingIPRouterCreateOpts) ToFloatingIPCreateMap() (map[string]any, error) {
	return gophercloud.BuildRequestBody(opts, "floatingip")
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/tests/unit/extensions/test_l3.py#L3500-L3539
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1345-L1444
func TestGophercloudCreatesFloatingIPOnRequestedRouter(t *testing.T) {
	for _, withPort := range []bool{false, true} {
		name := "router without a port"
		if withPort {
			name = "router without a direct internal interface"
		}
		t.Run(name, func(t *testing.T) {
			instance := startServer(t, "")
			provider := authenticate(t, instance)
			resources := createFloatingIPResources(t, provider)
			client := resources.service
			ctx := t.Context()
			_, err := routers.RemoveInterface(ctx, client, resources.routerID, routers.RemoveInterfaceOpts{
				SubnetID: resources.subnetID,
			}).Extract()
			require.NoError(t, err)
			opts := floatingIPRouterCreateOpts{
				CreateOpts: floatingips.CreateOpts{FloatingNetworkID: resources.externalNetworkID},
				RouterID:   &resources.routerID,
			}
			if withPort {
				opts.PortID = resources.portID
			}

			created, err := floatingips.Create(ctx, client, opts).Extract()

			require.NoError(t, err)
			assert.Equal(t, resources.routerID, created.RouterID)
			assert.Equal(t, "DOWN", created.Status)
			read, err := floatingips.Get(ctx, client, created.ID).Extract()
			require.NoError(t, err)
			if withPort {
				assert.Equal(t, resources.portID, read.PortID)
				assert.Equal(t, resources.fixedIP, read.FixedIP)
				assert.Equal(t, "ACTIVE", read.Status)
			} else {
				assert.Empty(t, read.PortID)
				assert.Empty(t, read.FixedIP)
				assert.Equal(t, "DOWN", read.Status)
			}
			assert.Equal(t, resources.routerID, read.RouterID)

			description := "selected gateway"
			updated, err := floatingips.Update(ctx, client, created.ID, floatingips.UpdateOpts{
				Description: &description,
			}).Extract()
			if withPort {
				// Updating an associated port without router_id uses automatic router selection.
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, resources.routerID, updated.RouterID)
				assert.Equal(t, description, updated.Description)
				assert.Equal(t, "DOWN", updated.Status)

				// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L464-L476
				status, headers, body := request(t, instance, http.MethodDelete,
					routersPath+"/"+resources.routerID, "",
					map[string]string{"X-Auth-Token": provider.Token()})

				requireJSON(t, headers)
				assert.Equal(t, http.StatusConflict, status, "%s", body)
				assertPortNeutronError(t, body, "RouterExternalGatewayInUseByFloatingIp")

				require.NoError(t, floatingips.Delete(ctx, client, created.ID).ExtractErr())
				assert.NoError(t, routers.Delete(ctx, client, resources.routerID).ExtractErr())
			}
		})
	}
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1446-L1492
func TestGophercloudAssociatesRouterOnlyFloatingIPKeepingRequestedRouter(t *testing.T) {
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
		RouterID:   &selected.ID,
	}).Extract()
	require.NoError(t, err)
	empty := ""

	unassociated, err := floatingips.Update(ctx, client, created.ID, floatingips.UpdateOpts{
		PortID: &empty,
	}).Extract()

	require.NoError(t, err)
	assert.Empty(t, unassociated.PortID)
	assert.Empty(t, unassociated.FixedIP)
	assert.Equal(t, selected.ID, unassociated.RouterID)
	assert.Equal(t, "DOWN", unassociated.Status)

	associated, err := floatingips.Update(ctx, client, created.ID, floatingips.UpdateOpts{
		PortID: &resources.portID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, resources.portID, associated.PortID)
	assert.Equal(t, resources.fixedIP, associated.FixedIP)
	assert.Equal(t, selected.ID, associated.RouterID)
	assert.NotEqual(t, resources.routerID, associated.RouterID)
	assert.Equal(t, "DOWN", associated.Status)
	read, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, read.RouterID)
	assert.Equal(t, "ACTIVE", read.Status)
}

// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/floatingip_router_writable.py#L51-L61
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1345-L1359
func TestFloatingIPRequestedRouterWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	ctx := t.Context()
	withoutGateway, err := routers.Create(ctx, resources.service, routers.CreateOpts{Name: "no-gateway"}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := func(routerJSON, extra string) (int, []byte) {
		t.Helper()
		payload := fmt.Sprintf(`{"floatingip":{"floating_network_id":%q,"router_id":%s%s}}`,
			resources.externalNetworkID, routerJSON, extra)
		status, headers, body := request(t, instance, http.MethodPost, floatingIPsPath, payload, auth)
		requireJSON(t, headers)
		return status, body
	}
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
			name: "router without gateway", value: fmt.Sprintf("%q", withoutGateway.ID),
			status: http.StatusConflict, kind: "Conflict", text: "An unknown exception occurred.",
		},
		{
			name: "invalid UUID", value: `"not-a-uuid"`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: 'not-a-uuid' is not a valid UUID.",
		},
		{
			name: "number", value: `42`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: '42' is not a valid UUID.",
		},
		{
			name: "boolean", value: `true`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: 'True' is not a valid UUID.",
		},
		{
			name: "array", value: `[]`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			text: "Invalid input for router_id. Reason: '[]' is not a valid UUID.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := create(tc.value, "")

			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, errorBody(tc.kind, tc.text), string(body))
		})
	}

	status, body := create(fmt.Sprintf("%q", resources.routerID), "")

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var routerOnly struct {
		FloatingIP map[string]json.RawMessage `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &routerOnly))
	assert.JSONEq(t, fmt.Sprintf("%q", resources.routerID), string(routerOnly.FloatingIP["router_id"]))
	assert.JSONEq(t, `null`, string(routerOnly.FloatingIP["port_id"]))
	assert.JSONEq(t, `null`, string(routerOnly.FloatingIP["fixed_ip_address"]))
	assert.JSONEq(t, `"DOWN"`, string(routerOnly.FloatingIP["status"]))

	status, body = create(`null`, fmt.Sprintf(`,"port_id":%q`, resources.portID))

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		FloatingIP struct {
			ID       string `json:"id"`
			RouterID string `json:"router_id"`
		} `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, resources.routerID, created.FloatingIP.RouterID)
	status, _, body = request(t, instance, http.MethodPut, floatingIPsPath+"/"+created.FloatingIP.ID,
		fmt.Sprintf(`{"floatingip":{"router_id":%q}}`, resources.routerID), auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assertPortNeutronError(t, body, "BadRequest")

	second := authenticateSecond(t, instance)
	foreignAuth := map[string]string{"X-Auth-Token": second.Token()}
	payload := fmt.Sprintf(`{"floatingip":{"floating_network_id":%q,"router_id":%q}}`,
		resources.externalNetworkID, resources.routerID)
	status, headers, body := request(t, instance, http.MethodPost, floatingIPsPath, payload, foreignAuth)

	requireJSON(t, headers)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, errorBody("RouterNotFound",
		fmt.Sprintf("Router %s could not be found", resources.routerID)), string(body))
}
