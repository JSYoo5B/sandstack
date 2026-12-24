package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4532-L4558
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1175-L1211
func TestNovaResizeComparesFlavorWithImageSettingsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	serverID := fixture.bootImage(t, "plain", fixture.image(t, "pinned", specs{
		"hw_cpu_policy": "dedicated", "hw_pmu": "no", "hw_virtio_packed_ring": "no",
	}))
	for _, test := range []struct {
		name    string
		flavor  specs
		message string
	}{
		{"policy", specs{"hw:cpu_policy": "shared"},
			"Image property 'hw_cpu_policy' is not permitted to override CPU pinning policy set against the flavor"},
		{"ring", specs{"hw:virtio_packed_ring": "yes", "hw:cpu_policy": "shared"},
			"Flavor has hw:virtio_packed_ring extra spec explicitly set to True, conflicting with image which has " +
				"hw_virtio_packed_ring explicitly set to False."},
		{"alias", specs{"pci_passthrough:alias": "gpu:1"}, "PCI alias gpu is not defined"},
		{"cpus", specs{"hw:numa_nodes": "1", "hw:numa_cpus.0": "3-1", "hw:numa_mem.0": "512"},
			"Invalid instance image."},
	} {
		fixture.flavor(t, test.name, test.flavor)

		status, headers, body := fixture.act(t, serverID, `{"resize":{"flavorRef":"`+test.name+`"}}`)

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
	}
	for _, test := range []struct {
		name   string
		flavor specs
		class  string
	}{
		{"memory", specs{"hw:numa_nodes": "1", "hw:numa_cpus.0": "0-3", "hw:numa_mem.0": "half"}, "ValueError"},
		{"pmu", specs{"hw:pmu": "yes"}, "NotImplementedError"},
	} {
		fixture.flavor(t, test.name, test.flavor)

		status, _, body := fixture.act(t, serverID, `{"resize":{"flavorRef":"`+test.name+`"}}`)

		require.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class '"+test.class+"'>")
	}
	fixture.flavor(t, "agreeing", specs{"hw:cpu_policy": "dedicated", "hw:pmu": "no"})

	status, _, body := fixture.act(t, serverID, `{"resize":{"flavorRef":"agreeing"}}`)

	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4540-L4553
func TestNovaVolumeBackedResizeChecksGuestSettingsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	fixture.flavor(t, "alias", specs{"pci_passthrough:alias": "gpu:1"})
	volumeID := createBootableVolume(t, fixture.instance, fixture.clients.volume)
	status, _, body := computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"plain","block_device_mapping_v2":[{"boot_index":0,"uuid":"`+
			volumeID+`","source_type":"volume","destination_type":"volume"}]}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, headers, body := fixture.act(t, createdServerID(t, body), `{"resize":{"flavorRef":"alias"}}`)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "PCI alias gpu is not defined", status, headers, body)
}
