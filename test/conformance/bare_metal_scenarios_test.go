package conformance

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/nodes"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bareMetalNodes(t *testing.T, env *Env) {
	env.RequireService("baremetal", openstack.NewBareMetalV1)
	client := env.Admin().BareMetal("1.72")
	ctx := env.Ctx()

	node, err := nodes.Create(ctx, client, nodes.CreateOpts{
		Driver: "fake-hardware", Name: env.Name("node"), ResourceClass: env.Name("class"),
		DriverInfo: map[string]any{"ipmi_password": "made-up"}, Properties: map[string]any{"cpus": "4"},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("node "+node.UUID, func(ctx context.Context) error {
		return removeNode(ctx, client, node.UUID)
	})
	assert.Equal(t, "enroll", node.ProvisionState)

	_, err = nodes.Update(ctx, client, node.UUID, nodes.UpdateOpts{
		nodes.UpdateOperation{Op: nodes.ReplaceOp, Path: "/properties/cpus", Value: "8"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, nodes.ChangeProvisionState(ctx, client, node.UUID,
		nodes.ProvisionStateOpts{Target: nodes.TargetManage}).ExtractErr())
	env.Poll("manageable node", func(ctx context.Context) error {
		return nodes.WaitForProvisionState(ctx, client, node.UUID, nodes.Manageable)
	})
	require.NoError(t, nodes.SetMaintenance(ctx, client, node.UUID,
		nodes.MaintenanceOpts{Reason: "conformance"}).ExtractErr())
	require.NoError(t, nodes.UnsetMaintenance(ctx, client, node.UUID).ExtractErr())

	address := bareMetalMAC()
	env.normalizer.Scrub(address, "node-mac")
	port, err := ports.Create(ctx, client, ports.CreateOpts{NodeUUID: node.UUID, Address: address}).Extract()
	require.NoError(t, err)
	env.Cleanup("port "+port.UUID, func(ctx context.Context) error {
		return ports.Delete(ctx, client, port.UUID).ExtractErr()
	})
	page, err := ports.List(client, ports.ListOpts{NodeUUID: node.UUID}).AllPages(ctx)
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(page)
	require.NoError(t, err)
	assert.Len(t, listedPorts, 1)
	page, err = nodes.List(client, nodes.ListOpts{ResourceClass: env.Name("class")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := nodes.ExtractNodes(page)
	require.NoError(t, err)
	assert.Len(t, listed, 1)

	_, nameErr := nodes.Create(ctx, client, nodes.CreateOpts{Driver: "fake-hardware", Name: env.Name("node")}).Extract()
	assertStatusCode(t, nameErr, http.StatusConflict)
	_, driverErr := nodes.Create(ctx, client, nodes.CreateOpts{
		Driver: env.Name("driver"), Name: env.Name("unknown"),
	}).Extract()
	assertStatusCode(t, driverErr, http.StatusBadRequest)
	_, addressErr := ports.Create(ctx, client, ports.CreateOpts{NodeUUID: node.UUID, Address: address}).Extract()
	assertStatusCode(t, addressErr, http.StatusConflict)
	assertStatusCode(t, nodes.ChangeProvisionState(ctx, client, node.UUID,
		nodes.ProvisionStateOpts{Target: nodes.TargetRebuild}).ExtractErr(), http.StatusBadRequest)

	require.NoError(t, ports.Delete(ctx, client, port.UUID).ExtractErr())
	require.NoError(t, nodes.Delete(ctx, client, node.UUID).ExtractErr())
	assertStatusCode(t, nodes.Get(ctx, client, node.UUID).Err, http.StatusNotFound)
}

func removeNode(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		err := nodes.Delete(ctx, client, id).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusConflict) {
			return false, nil
		}
		return err == nil, err
	})
}

func bareMetalMAC() string {
	raw := randomBytes(5)
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", raw[0], raw[1], raw[2], raw[3], raw[4])
}
