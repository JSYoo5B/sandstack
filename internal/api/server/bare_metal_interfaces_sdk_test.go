package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/allocations"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/drivers"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/nodes"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The noop network interface takes any VIF and keeps none of them.
func TestGophercloudAttachesVirtualInterfacesToANode(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode("")

	attached := nodes.AttachVirtualInterface(t.Context(), client, node,
		nodes.VirtualInterfaceOpts{ID: "vif-1"}).ExtractErr()
	listed, err := nodes.ListVirtualInterfaces(t.Context(), client, node).Extract()
	require.NoError(t, err)
	detached := nodes.DetachVirtualInterface(t.Context(), client, node, "vif-1").ExtractErr()

	assert.NoError(t, attached)
	assert.Empty(t, listed)
	assert.NoError(t, detached)
}

func TestGophercloudSetsTheRAIDConfigurationOfANode(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode("")
	size := 100

	err := nodes.SetRAIDConfig(t.Context(), client, node, nodes.RAIDConfigOpts{
		LogicalDisks: []nodes.LogicalDisk{{
			SizeGB: &size, RAIDLevel: nodes.RAID1, Controller: "software",
			PhysicalDisks: []any{map[string]string{"size": "> 100"}, map[string]string{"size": "> 100"}},
		}},
	}).ExtractErr()
	require.NoError(t, err)
	stored, err := nodes.Get(t.Context(), client, node).Extract()
	require.NoError(t, err)
	firmware, err := nodes.ListFirmware(t.Context(), client, node).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"logical_disks": []any{map[string]any{
		"size_gb": float64(100), "raid_level": "1", "controller": "software",
		"physical_disks": []any{map[string]any{"size": "> 100"}, map[string]any{"size": "> 100"}},
	}}}, stored.TargetRAIDConfig)
	assert.Empty(t, firmware)
}

// The no-vendor interface has no method on a node or on its driver.
func TestGophercloudFindsNoVendorPassthruMethods(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode("")

	nodeMethods, err := nodes.ListVendorPassthruMethods(t.Context(), client, node).Extract()
	require.NoError(t, err)
	driverMethods, err := drivers.ListVendorPassthruMethods(t.Context(), client, "fake-hardware").Extract()
	require.NoError(t, err)
	nodeCall := nodes.CallVendorPassthru(t.Context(), client, node, http.MethodPost,
		nodes.VendorPassthruCallOpts{Method: "blink", Body: map[string]any{"times": 1}}).Err
	driverCall := drivers.CallVendorPassthru(t.Context(), client, "fake-hardware", http.MethodPost,
		drivers.VendorPassthruCallOpts{Method: "blink", Body: map[string]any{"times": 1}}).Err

	assert.Empty(t, nodeMethods)
	assert.Empty(t, driverMethods)
	for _, refused := range []error{nodeCall, driverCall} {
		assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusBadRequest), "%v", refused)
		assert.ErrorContains(t, refused, "No handler for method blink")
	}
}

// An allocated node keeps its ports as they are, so the port changes first.
func TestGophercloudUpdatesPortsAndListsAllocations(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode(`,"resource_class":"gold"`)
	require.NoError(t, nodes.ChangePowerState(t.Context(), client, node,
		nodes.PowerStateOpts{Target: nodes.PowerOff}).ExtractErr())
	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NodeUUID: node, Address: "52:54:00:12:34:56",
	}).Extract()
	require.NoError(t, err)

	updated, err := ports.Update(t.Context(), client, port.UUID, ports.UpdateOpts{
		ports.UpdateOperation{Op: ports.ReplaceOp, Path: "/address", Value: "52:54:00:65:43:21"},
	}).Extract()
	require.NoError(t, err)
	created, err := allocations.Create(t.Context(), client, allocations.CreateOpts{ResourceClass: "gold"}).Extract()
	require.NoError(t, err)
	allocationPage, err := allocations.List(client, allocations.ListOpts{ResourceClass: "gold"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := allocations.ExtractAllocations(allocationPage)
	require.NoError(t, err)

	assert.Equal(t, port.UUID, updated.UUID)
	assert.Equal(t, "52:54:00:65:43:21", updated.Address)
	require.Len(t, listed, 1)
	assert.Equal(t, created.UUID, listed[0].UUID)
	assert.Equal(t, node, listed[0].NodeUUID)
}
