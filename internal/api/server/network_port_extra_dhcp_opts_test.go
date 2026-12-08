package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/extradhcpopts"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type portWithExtraDHCPOptions struct {
	ports.Port
	extradhcpopts.ExtraDHCPOptsExt
}

func assertDHCPOptionUpdatePreservesPort(t *testing.T, before, after ports.Port) {
	t.Helper()
	assert.Equal(t, before.CreatedAt, after.CreatedAt)
	assert.Equal(t, before.RevisionNumber+1, after.RevisionNumber)
	assert.False(t, after.UpdatedAt.Before(before.UpdatedAt))
	expected := before
	expected.RevisionNumber, expected.UpdatedAt = after.RevisionNumber, after.UpdatedAt
	assert.Equal(t, expected, after)
}

// Each transaction bumps the parent once even when multiple related option rows change.
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/services/revisions/revision_plugin.py#L76-L108
func TestGophercloudManagesExtraDHCPOptionsOnBoundIPv4Port(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "PXE metadata parent"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.97.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	parentBaseline, err := networks.Get(t.Context(), client, parent.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	create := extradhcpopts.CreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{
			NetworkID: parent.ID, Name: "PXE port", Description: "preserved metadata%2F+",
			FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: "198.18.97.2"}},
		},
		ExtraDHCPOpts: []extradhcpopts.CreateExtraDHCPOpt{
			{OptName: "bootfile-name", OptValue: "pxelinux%2F+0"},
			{OptName: "tftp-server", OptValue: "192.0.2.53"},
			{OptName: "bootfile-name", OptValue: "boot%2F+v6.efi", IPVersion: gophercloud.IPv6},
		},
	}
	var created portWithExtraDHCPOptions
	require.NoError(t, ports.Create(t.Context(), client, create).ExtractInto(&created))
	expectedOptions := []extradhcpopts.ExtraDHCPOpt{
		{OptName: "bootfile-name", OptValue: "pxelinux%2F+0", IPVersion: 4},
		{OptName: "tftp-server", OptValue: "192.0.2.53", IPVersion: 4},
		{OptName: "bootfile-name", OptValue: "boot%2F+v6.efi", IPVersion: 6},
	}
	assert.ElementsMatch(t, expectedOptions, created.ExtraDHCPOpts)
	require.Equal(t, []ports.IP{{SubnetID: subnet.ID, IPAddress: "198.18.97.2"}}, created.FixedIPs)
	read := func() portWithExtraDHCPOptions {
		t.Helper()
		var value portWithExtraDHCPOptions
		require.NoError(t, ports.Get(t.Context(), client, created.ID).ExtractInto(&value))
		return value
	}
	assertReadAndList := func(expected portWithExtraDHCPOptions) {
		t.Helper()
		current := read()
		assert.Equal(t, expected.Port, current.Port)
		assert.ElementsMatch(t, expected.ExtraDHCPOpts, current.ExtraDHCPOpts)
		pages, err := ports.List(client, ports.ListOpts{ID: created.ID}).AllPages(t.Context())
		require.NoError(t, err)
		var listed []portWithExtraDHCPOptions
		require.NoError(t, ports.ExtractPortsInto(pages, &listed))
		require.Len(t, listed, 1)
		assert.Equal(t, expected.Port, listed[0].Port)
		assert.ElementsMatch(t, expected.ExtraDHCPOpts, listed[0].ExtraDHCPOpts)
	}
	assertReadAndList(created)
	attached, err := attachinterfaces.Create(t.Context(), compute, fixtureServerID,
		attachinterfaces.CreateOpts{PortID: created.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, attached.PortID)
	bound := read()
	require.Equal(t, fixtureServerID, bound.DeviceID)
	require.Equal(t, "compute:nova", bound.DeviceOwner)
	assert.Equal(t, created.FixedIPs, bound.FixedIPs)
	assert.ElementsMatch(t, expectedOptions, bound.ExtraDHCPOpts)
	newBootfile := "images%2F+installer.efi"
	update := extradhcpopts.UpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{},
		ExtraDHCPOpts: []extradhcpopts.UpdateExtraDHCPOpt{
			{OptName: "bootfile-name", OptValue: &newBootfile},
			{OptName: "tftp-server", OptValue: nil},
		},
	}
	var updated portWithExtraDHCPOptions
	require.NoError(t, ports.Update(t.Context(), client, created.ID, update).ExtractInto(&updated))
	expectedOptions = []extradhcpopts.ExtraDHCPOpt{
		{OptName: "bootfile-name", OptValue: newBootfile, IPVersion: 4},
		{OptName: "bootfile-name", OptValue: "boot%2F+v6.efi", IPVersion: 6},
	}
	assertDHCPOptionUpdatePreservesPort(t, bound.Port, updated.Port)
	assert.ElementsMatch(t, expectedOptions, updated.ExtraDHCPOpts)
	assertReadAndList(updated)
	var unchanged portWithExtraDHCPOptions
	require.NoError(t, ports.Update(t.Context(), client, created.ID, extradhcpopts.UpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{},
		ExtraDHCPOpts: []extradhcpopts.UpdateExtraDHCPOpt{
			{OptName: "bootfile-name", OptValue: &newBootfile},
		},
	}).ExtractInto(&unchanged))
	assert.Equal(t, updated.Port, unchanged.Port)
	assert.ElementsMatch(t, expectedOptions, unchanged.ExtraDHCPOpts)
	// A normal port update omits the extension and preserves both versioned rows.
	renamed := "PXE annotated port"
	var omitted portWithExtraDHCPOptions
	require.NoError(t, ports.Update(t.Context(), client, created.ID, ports.UpdateOpts{Name: &renamed}).ExtractInto(&omitted))
	expectedBase := updated.Port
	expectedBase.Name = renamed
	assertDHCPOptionUpdatePreservesPort(t, expectedBase, omitted.Port)
	assert.ElementsMatch(t, expectedOptions, omitted.ExtraDHCPOpts)
	assertReadAndList(omitted)
	require.NoError(t, attachinterfaces.Delete(t.Context(), compute, fixtureServerID, created.ID).ExtractErr())
	detached := read()
	assert.Empty(t, detached.DeviceID)
	assert.ElementsMatch(t, expectedOptions, detached.ExtraDHCPOpts)
	require.NoError(t, ports.Delete(t.Context(), client, created.ID).ExtractErr())
	_, err = ports.Get(t.Context(), client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = networks.Get(t.Context(), client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	parentRead, err := networks.Get(t.Context(), client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parentBaseline, parentRead)
}
