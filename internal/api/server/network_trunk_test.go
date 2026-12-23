package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const trunkPath = "/network/v2.0/trunks"

func createTrunkPorts(t *testing.T, client *gophercloud.ServiceClient, count int) []string {
	t.Helper()
	ids := make([]string, count)
	for i := range ids {
		port, err := ports.Create(t.Context(), client, ports.CreateOpts{NetworkID: fixtureNetworkID}).Extract()
		require.NoError(t, err)
		ids[i] = port.ID
	}
	return ids
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/trunks/requests.go
func TestGophercloudManagesTrunks(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	ids := createTrunkPorts(t, client, 3)

	created, err := trunks.Create(ctx, client, trunks.CreateOpts{
		Name: "trunk", PortID: ids[0],
		Subports: []trunks.Subport{{PortID: ids[1], SegmentationType: "vlan", SegmentationID: 100}},
	}).Extract()
	require.NoError(t, err)
	added, err := trunks.AddSubports(ctx, client, created.ID, trunks.AddSubportsOpts{
		Subports: []trunks.Subport{{PortID: ids[2], SegmentationType: "vlan", SegmentationID: 101}},
	}).Extract()
	require.NoError(t, err)
	listedSubports, err := trunks.GetSubports(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	parentErr := ports.Delete(ctx, client, ids[0]).ExtractErr()
	subportErr := ports.Delete(ctx, client, ids[1]).ExtractErr()
	removed, err := trunks.RemoveSubports(ctx, client, created.ID, trunks.RemoveSubportsOpts{
		Subports: []trunks.RemoveSubport{{PortID: ids[1]}},
	}).Extract()
	require.NoError(t, err)
	down := false
	disabled, err := trunks.Update(ctx, client, created.ID, trunks.UpdateOpts{AdminStateUp: &down}).Extract()
	require.NoError(t, err)
	disabledDeleteErr := trunks.Delete(ctx, client, created.ID).ExtractErr()
	up := true
	_, err = trunks.Update(ctx, client, created.ID, trunks.UpdateOpts{AdminStateUp: &up}).Extract()
	require.NoError(t, err)
	require.NoError(t, attributestags.Add(ctx, client, "trunks", created.ID, "blue").ExtractErr())
	shown, err := trunks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := trunks.List(client, trunks.ListOpts{Tags: "blue", PortID: ids[0]}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := trunks.ExtractTrunks(pages)
	require.NoError(t, err)
	require.NoError(t, trunks.Delete(ctx, client, created.ID).ExtractErr())
	_, missingErr := trunks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, ports.Delete(ctx, client, ids[0]).ExtractErr())

	assert.Equal(t, "ACTIVE", created.Status)
	assert.True(t, created.AdminStateUp)
	assert.Equal(t, ids[0], created.PortID)
	require.Len(t, added.Subports, 2)
	assert.Equal(t, added.Subports, listedSubports)
	assert.True(t, gophercloud.ResponseCodeIs(parentErr, http.StatusConflict), "%v", parentErr)
	assert.True(t, gophercloud.ResponseCodeIs(subportErr, http.StatusConflict), "%v", subportErr)
	require.Len(t, removed.Subports, 1)
	assert.Equal(t, ids[2], removed.Subports[0].PortID)
	assert.False(t, disabled.AdminStateUp)
	assert.True(t, gophercloud.ResponseCodeIs(disabledDeleteErr, http.StatusConflict), "%v", disabledDeleteErr)
	assert.Equal(t, []string{"blue"}, shown.Tags)
	require.Len(t, listed, 1)
	assert.Equal(t, shown.ID, listed[0].ID)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/plugin.py#L87-L109
func TestNeutronPortReportsTrunkDetails(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ids := createTrunkPorts(t, client, 2)
	subport, err := ports.Get(t.Context(), client, ids[1]).Extract()
	require.NoError(t, err)
	trunk, err := trunks.Create(t.Context(), client, trunks.CreateOpts{
		PortID:   ids[0],
		Subports: []trunks.Subport{{PortID: ids[1], SegmentationType: "vlan", SegmentationID: 100}},
	}).Extract()
	require.NoError(t, err)
	portPath := "/network/v2.0/ports/"

	_, _, parentBody := request(t, instance, http.MethodGet, portPath+ids[0]+"?fields=trunk_details", "", auth)
	_, _, listBody := request(t, instance, http.MethodGet,
		"/network/v2.0/ports?id="+ids[0]+"&fields=trunk_details", "", auth)
	_, _, childBody := request(t, instance, http.MethodGet, portPath+ids[1]+"?fields=trunk_details", "", auth)

	details := `{"trunk_details":{"trunk_id":"` + trunk.ID + `","sub_ports":[{"port_id":"` + ids[1] +
		`","segmentation_type":"vlan","segmentation_id":100,"mac_address":"` + subport.MACAddress + `"}]}}`
	assert.JSONEq(t, `{"port":`+details+`}`, string(parentBody))
	assert.JSONEq(t, `{"ports":[`+details+`]}`, string(listBody))
	assert.JSONEq(t, `{"port":{}}`, string(childBody))
}

func TestTrunkSurvivesPortFaultCancellation(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent := createTrunkPorts(t, client, 1)[0]
	trunk, err := trunks.Create(t.Context(), client, trunks.CreateOpts{PortID: parent}).Extract()
	require.NoError(t, err)

	status, _, _ := request(t, instance, http.MethodDelete,
		"/_sandstack/network/ports/"+parent+"/unavailable-update", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})

	require.Equal(t, http.StatusNoContent, status)
	_, err = trunks.Get(t.Context(), client, trunk.ID).Extract()
	assert.NoError(t, err)
}

func TestTrunkKeepsFloatingIPPortFromDeletion(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, token)
	externalID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"router:external":true}}`, token)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"203.0.113.0/24"}}`, token)
	floatingIPID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+externalID+`"}}`, token)
	pages, err := ports.List(client, ports.ListOpts{DeviceID: floatingIPID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	trunk, err := trunks.Create(t.Context(), client, trunks.CreateOpts{PortID: listed[0].ID}).Extract()
	require.NoError(t, err)
	path, auth := networkPath+"/v2.0/floatingips/"+floatingIPID, map[string]string{"X-Auth-Token": token}

	refused, _, body := request(t, instance, http.MethodDelete, path, "", auth)
	kept, _, _ := request(t, instance, http.MethodGet, path, "", auth)
	require.NoError(t, trunks.Delete(t.Context(), client, trunk.ID).ExtractErr())
	deleted, _, _ := request(t, instance, http.MethodDelete, path, "", auth)

	assert.Equal(t, http.StatusConflict, refused)
	assert.Contains(t, string(body), "PortInUseAsTrunkParent")
	assert.Equal(t, http.StatusOK, kept)
	assert.Equal(t, http.StatusNoContent, deleted)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/rules.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1413-L1468
func TestNeutronTrunkWireRefusals(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ids := createTrunkPorts(t, client, 3)
	trunk, err := trunks.Create(t.Context(), client, trunks.CreateOpts{
		PortID:   ids[0],
		Subports: []trunks.Subport{{PortID: ids[1], SegmentationType: "vlan", SegmentationID: 100}},
	}).Extract()
	require.NoError(t, err)
	missing := "00000000-0000-0000-0000-000000000009"
	entry := func(portID, rest string) string {
		return `{"sub_ports":[{"port_id":"` + portID + `"` + rest + `}]}`
	}
	cases := []struct {
		name, method, path, body string
		status                   int
		kind, message            string
	}{
		{
			name: "port is required", method: http.MethodPost, path: trunkPath, body: `{"trunk":{}}`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			message: "Failed to parse request. Required attribute 'port_id' not specified",
		},
		{
			name: "status is read only", method: http.MethodPost, path: trunkPath,
			body:   `{"trunk":{"port_id":"` + ids[2] + `","status":"ACTIVE"}}`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "Attribute 'status' not allowed in POST",
		},
		{
			name: "parent already has a trunk", method: http.MethodPost, path: trunkPath,
			body:   `{"trunk":{"port_id":"` + ids[0] + `"}}`,
			status: http.StatusConflict, kind: "ParentPortInUse",
			message: "Port " + ids[0] + " is currently in use and is not eligible for use as a parent port.",
		},
		{
			name: "parent is a subport", method: http.MethodPost, path: trunkPath,
			body:   `{"trunk":{"port_id":"` + ids[1] + `"}}`,
			status: http.StatusConflict, kind: "TrunkPortInUse",
			message: "Port " + ids[1] + " is in use by another trunk.",
		},
		{
			name: "unknown parent", method: http.MethodPost, path: trunkPath,
			body:   `{"trunk":{"port_id":"` + missing + `"}}`,
			status: http.StatusNotFound, kind: "PortNotFound", message: "Port " + missing + " could not be found.",
		},
		{
			name: "segmentation is missing", method: http.MethodPut, path: "/add_subports", body: entry(ids[2], ""),
			status: http.StatusBadRequest, kind: "InvalidInput",
			message: "Invalid input for operation: Invalid subport details '{'port_id': '" + ids[2] +
				"'}': missing segmentation information. Must specify both segmentation_id and segmentation_type.",
		},
		{
			name: "segmentation is out of range", method: http.MethodPut, path: "/add_subports",
			body:   entry(ids[2], `,"segmentation_type":"vlan","segmentation_id":4095`),
			status: http.StatusBadRequest, kind: "InvalidInput",
			message: "Invalid input for operation: Segmentation ID '4095' is not in range.",
		},
		{
			name: "network segmentation is not VLAN", method: http.MethodPut, path: "/add_subports",
			body:   entry(ids[2], `,"segmentation_type":"inherit"`),
			status: http.StatusBadRequest, kind: "InvalidInput",
			message: "Invalid input for operation: Unknown segmentation_type 'geneve'.",
		},
		{
			name: "segmentation is taken", method: http.MethodPut, path: "/add_subports",
			body:   entry(ids[2], `,"segmentation_type":"vlan","segmentation_id":"100"`),
			status: http.StatusConflict, kind: "DuplicateSubPort",
			message: "segmentation_type vlan and segmentation_id 100 already in use on trunk " + trunk.ID + ".",
		},
		{
			name: "subport is absent", method: http.MethodPut, path: "/remove_subports", body: entry(ids[2], ""),
			status: http.StatusNotFound, kind: "SubPortNotFound",
			message: "SubPort " + ids[2] + " on trunk " + trunk.ID + " could not be found.",
		},
		{
			name: "action body is missing", method: http.MethodPut, path: "/add_subports",
			status: http.StatusInternalServerError, kind: "HTTPInternalServerError",
			message: "Request Failed: internal server error while processing your request.",
		},
		{
			name: "port cannot change", method: http.MethodPut, path: "",
			body:   `{"trunk":{"port_id":"` + ids[2] + `"}}`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "Cannot update read-only attribute port_id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path != trunkPath {
				path = trunkPath + "/" + trunk.ID + path
			}

			status, _, body := request(t, instance, tc.method, path, tc.body, auth)

			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, neutronErrorBody(tc.kind, tc.message), string(body))
		})
	}
}
