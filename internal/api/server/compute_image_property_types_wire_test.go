package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L365-L374
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L342-L702
func TestNovaRefusesUnreadableImagePropertiesWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	serverID := fixture.bootImage(t, "plain", fixtureImageID)
	for _, test := range []struct{ name, value, message string }{
		{"hw_disk_bus", "nvme", "Field value nvme is invalid"},
		{"hw_cpu_policy", "bogus", "Field value bogus is invalid"},
		{"hw_vif_model", "Bogus", "Field value bogus is invalid"},
		{"hw_scsi_model", "virtio", "Field value virtio is invalid"},
		{"os_type", "BSD", "Field value bsd is invalid"},
		{"hw_cpu_cores", "two", "invalid literal for int() with base 10: 'two'"},
		{"hw_vm_mode", "Lxc", "Virtual machine mode 'Lxc' is not valid"},
		{"img_hv_type", "Vmm", "Hypervisor virt type 'Vmm' is not valid"},
		{"architecture", "z80", "Architecture name 'z80' is not valid"},
		{"vmware_adaptertype", "nvme", "Field value nvme is invalid"},
		{"hypervisor_version_requires", "6.0", "Version 6.0 is not a valid predicate in field img_hv_requested_version"},
	} {
		t.Run(test.name, func(t *testing.T) {
			imageID := fixture.image(t, "unreadable", specs{test.name: test.value})

			status, headers, body := computeVersionCall(t, fixture.instance, fixture.token, "2.1",
				http.MethodPost, "/servers",
				`{"server":{"name":"web","flavorRef":"plain","imageRef":"`+imageID+`"}}`)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest",
				"Invalid image metadata. Error: "+test.message, status, headers, body)

			status, headers, body = fixture.act(t, serverID, `{"rebuild":{"imageRef":"`+imageID+`"}}`)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest",
				"Invalid image metadata. Error: "+test.message, status, headers, body)

			status, _, body = fixture.act(t, serverID, `{"rescue":{"rescue_image_ref":"`+imageID+`"}}`)

			require.Equal(t, http.StatusInternalServerError, status, "%s", body)
			assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'ValueError'>")
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/fields.py#L385-L738
func TestNovaReadsImagePropertyAliasesWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)

	fixture.bootImage(t, "plain", fixture.image(t, "aliases", specs{
		"hw_architecture": "AMD64", "hw_scsi_model": "lsiLogicsas", "hw_vif_model": "VirtualVmxnet3",
		"hw_vm_mode": "hv", "img_hv_type": "xapi", "os_type": "Linux", "vmware_adaptertype": "ide",
		"img_hv_requested_version": ">=6.0, <7.2rc1", "hw_video_ram": " 16 ", "hw_boot_menu": "perhaps",
	}))
}

// The metadata of a boot volume has no image name for the refusal to load.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2130-L2227
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/base.py#L832-L840
func TestNovaBootVolumeFlagConflictHasNoImageNameWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "pmu", specs{"hw:pmu": "yes"})
	fixture.flavor(t, "queues", specs{"hw:vif_multiqueue_enabled": "yes"})
	volumeID := createBootableVolume(t, fixture.instance, fixture.clients.volume)
	require.NoError(t, volumes.SetImageMetadata(t.Context(), fixture.clients.volume, volumeID,
		volumes.ImageMetadataOpts{Metadata: map[string]string{
			"hw_pmu": "no", "hw_vif_multiqueue_enabled": "no",
		}}).ExtractErr())
	for _, flavorID := range []string{"pmu", "queues"} {
		status, _, body := computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"`+flavorID+`","block_device_mapping_v2":[{"boot_index":0,"uuid":"`+
				volumeID+`","source_type":"volume","destination_type":"volume"}]}}`)

		require.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'NotImplementedError'>")
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L342-L747
func TestNovaReadsImageNodesInPropertyOrderWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	create := func(properties specs) (int, http.Header, []byte) {
		return computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"plain","imageRef":"`+fixture.image(t, "broken", properties)+`"}}`)
	}

	status, _, body := create(specs{"hw_numa_cpus.0": "3-1", "hw_video_model": "bogus"})

	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'nova.exception.Invalid'>")

	status, headers, body := create(specs{"hw_numa_cpus.0": "3-1", "hw_disk_bus": "bogus"})

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid image metadata. Error: Field value bogus is invalid", status, headers, body)
}
