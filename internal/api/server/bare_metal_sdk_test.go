package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/allocations"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/conductors"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/drivers"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/nodes"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bareMetalClient signs in as the fixture user for the catalog, then takes the
// token of a system administrator, which the drivers need.
func bareMetalClient(t *testing.T) (*gophercloud.ServiceClient, bareMetalWire) {
	t.Helper()
	wire := newBareMetalWire(t)
	provider := authenticate(t, wire.instance)
	client, err := openstack.NewBareMetalV1(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	provider.SetToken(wire.token)
	client.Microversion = "1.87"
	return client, wire
}

func TestGophercloudDiscoversBareMetalVersions(t *testing.T) {
	client, _ := bareMetalClient(t)
	client.ResourceBase = client.Endpoint

	versions, err := apiversions.List(t.Context(), client).Extract()
	require.NoError(t, err)
	version, err := apiversions.Get(t.Context(), client, "v1").Extract()
	require.NoError(t, err)

	assert.Equal(t, "1.115", versions.DefaultVersion.Version)
	assert.Equal(t, "1.1", version.MinVersion)
}

func TestGophercloudManagesBareMetalNodes(t *testing.T) {
	client, _ := bareMetalClient(t)
	created, err := nodes.Create(t.Context(), client, nodes.CreateOpts{
		Driver: "fake-hardware", Name: "node-1", ResourceClass: "gold",
		DriverInfo: map[string]any{"ipmi_password": "secret"}, Properties: map[string]any{"cpus": "4"},
	}).Extract()
	require.NoError(t, err)

	updated, err := nodes.Update(t.Context(), client, created.UUID, nodes.UpdateOpts{
		nodes.UpdateOperation{Op: nodes.ReplaceOp, Path: "/properties/cpus", Value: "8"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, nodes.SetMaintenance(t.Context(), client, created.UUID,
		nodes.MaintenanceOpts{Reason: "check"}).ExtractErr())
	require.NoError(t, nodes.UnsetMaintenance(t.Context(), client, created.UUID).ExtractErr())
	require.NoError(t, nodes.ChangePowerState(t.Context(), client, created.UUID,
		nodes.PowerStateOpts{Target: nodes.PowerOn}).ExtractErr())
	validation, err := nodes.Validate(t.Context(), client, created.UUID).Extract()
	require.NoError(t, err)
	page, err := nodes.ListDetail(client, nodes.ListOpts{Driver: "fake-hardware"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := nodes.ExtractNodes(page)
	require.NoError(t, err)
	device, err := nodes.GetBootDevice(t.Context(), client, created.UUID).Extract()
	require.NoError(t, err)
	_, inventoryErr := nodes.GetInventory(t.Context(), client, created.UUID).Extract()

	assert.Equal(t, "8", updated.Properties["cpus"])
	assert.Equal(t, "******", updated.DriverInfo["ipmi_password"])
	assert.True(t, validation.Deploy.Result)
	require.Len(t, listed, 1)
	assert.Equal(t, "power on", listed[0].PowerState)
	assert.False(t, listed[0].CreatedAt.IsZero())
	assert.Equal(t, "pxe", device.BootDevice)
	assert.True(t, gophercloud.ResponseCodeIs(inventoryErr, http.StatusNotFound))

	require.NoError(t, nodes.Delete(t.Context(), client, created.UUID).ExtractErr())
	_, err = nodes.Get(t.Context(), client, created.UUID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}

func TestGophercloudWaitsForAHeldDeployment(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode("")
	wire.control(http.MethodPut, "/hold-operations")

	require.NoError(t, nodes.ChangeProvisionState(t.Context(), client, node, nodes.ProvisionStateOpts{
		Target: nodes.TargetActive, ConfigDrive: nodes.ConfigDrive{UserData: "hello"},
	}).ExtractErr())
	brief, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	waiting := nodes.WaitForProvisionState(brief, client, node, nodes.Active)
	busy := nodes.Delete(t.Context(), client, node).ExtractErr()
	wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
	finished := nodes.WaitForProvisionState(t.Context(), client, node, nodes.Active)

	assert.ErrorIs(t, waiting, context.DeadlineExceeded)
	assert.True(t, gophercloud.ResponseCodeIs(busy, http.StatusConflict))
	assert.NoError(t, finished)
}

func TestGophercloudManagesPortsAndAllocations(t *testing.T) {
	client, wire := bareMetalClient(t)
	node := wire.availableNode(`,"resource_class":"gold"`)
	require.NoError(t, nodes.ChangePowerState(t.Context(), client, node,
		nodes.PowerStateOpts{Target: nodes.PowerOff}).ExtractErr())

	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NodeUUID: node, Address: "52:54:00:12:34:56", PhysicalNetwork: "physnet1",
	}).Extract()
	require.NoError(t, err)
	page, err := ports.List(client, ports.ListOpts{NodeUUID: node}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(page)
	require.NoError(t, err)
	created, err := allocations.Create(t.Context(), client, allocations.CreateOpts{ResourceClass: "gold"}).Extract()
	require.NoError(t, err)
	allocation, err := allocations.Get(t.Context(), client, created.UUID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "physnet1", port.PhysicalNetwork)
	require.Len(t, listed, 1)
	assert.Equal(t, port.UUID, listed[0].UUID)
	assert.Equal(t, "allocating", created.State)
	assert.Equal(t, "active", allocation.State)
	assert.Equal(t, node, allocation.NodeUUID)
	require.NoError(t, allocations.Delete(t.Context(), client, created.UUID).ExtractErr())
	require.NoError(t, ports.Delete(t.Context(), client, port.UUID).ExtractErr())
}

func TestGophercloudReadsDriversAndConductors(t *testing.T) {
	client, _ := bareMetalClient(t)

	page, err := drivers.ListDrivers(client, drivers.ListDriversOpts{Detail: true}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := drivers.ExtractDrivers(page)
	require.NoError(t, err)
	_, unknown := drivers.GetDriverDetails(t.Context(), client, "ipmi").Extract()
	conductorPage, err := conductors.List(client, conductors.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	hosts, err := conductors.ExtractConductors(conductorPage)
	require.NoError(t, err)
	host, err := conductors.Get(t.Context(), client, "sandstack").Extract()
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, "fake-hardware", listed[0].Name)
	assert.Equal(t, "noop", listed[0].DefaultNetworkInterface)
	assert.True(t, gophercloud.ResponseCodeIs(unknown, http.StatusNotFound))
	require.Len(t, hosts, 1)
	assert.True(t, host.Alive)
	assert.Equal(t, []string{"fake-hardware"}, host.Drivers)
}
