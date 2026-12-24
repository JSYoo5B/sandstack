package compute

import (
	"regexp"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// imageProperty is a property whose value Nova reads into a typed field. Its
// refuse function returns the message for a value the field does not take.
type imageProperty struct {
	name   string
	refuse func(value string) string
}

// typedImageProperties keeps the order in which Nova reads the properties.
// Strings, booleans, and UUIDs take any value, so they are left out, as are
// the NUMA node lists, which imageNodes reads before firstPropertyAfterNodes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L342-L656
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/fields.py#L119-L892
var typedImageProperties = []imageProperty{
	{"hw_architecture", refuseArchitecture},
	{"hw_emulation_architecture", refuseArchitecture},
	{"hw_cdrom_bus", refuseDiskBus},
	{"hw_cpu_cores", refuseInteger},
	{"hw_cpu_sockets", refuseInteger},
	{"hw_cpu_max_cores", refuseInteger},
	{"hw_cpu_max_sockets", refuseInteger},
	{"hw_cpu_max_threads", refuseInteger},
	{"hw_cpu_policy", oneOf(cpuPolicies...)},
	{"hw_cpu_thread_policy", oneOf(cpuThreadPolicies...)},
	{"hw_cpu_threads", refuseInteger},
	{"hw_device_id", refuseInteger},
	{"hw_disk_bus", refuseDiskBus},
	{"hw_floppy_bus", refuseDiskBus},
	{"hw_firmware_type", oneOf("uefi", "bios")},
	{"hw_input_bus", oneOf("usb", "virtio")},
	{"hw_mem_encryption_model", oneOf("amd-sev", "amd-sev-es", "amd-sev-snp", "intel-tdx")},
	{"hw_numa_nodes", refuseInteger},
	{"hw_pci_numa_affinity_policy", oneOf(pciAffinityPolicies...)},
	{"hw_pointer_model", oneOf("usbtablet")},
	{"hw_rescue_bus", refuseDiskBus},
	{"hw_rescue_device", oneOf("cdrom", "disk", "floppy", "fs", "lun")},
	{"hw_rng_model", oneOf("virtio")},
	{"hw_serial_port_count", refuseInteger},
	{"hw_scsi_model", refuseSCSIModel},
	{"hw_video_model", oneOf("cirrus", "qxl", "vga", "vmvga", "xen", "virtio", "gop", "none", "bochs")},
	{"hw_video_ram", refuseInteger},
	{"hw_vif_model", refuseVIFModel},
	{"hw_viommu_model", oneOf("intel", "smmuv3", "virtio", "auto")},
	{"hw_vm_mode", refuseVMMode},
	{"hw_watchdog_action", oneOf("none", "pause", "poweroff", "reset", "disabled")},
	{"hw_tpm_model", oneOf("tpm-tis", "tpm-crb")},
	{"hw_tpm_version", oneOf("1.2", "2.0")},
	{"hw_ephemeral_encryption_format", oneOf("plain", "luks", "luksv2")},
	{"hw_maxphysaddr_mode", oneOf("passthrough", "emulate")},
	{"hw_maxphysaddr_bits", refuseInteger},
	{"hw_sound_model", oneOf(soundModels...)},
	{"hw_usb_model", oneOf("none", "nec-xhci", "qemu-xhci")},
	{"hw_redirected_usb_ports", refuseInteger},
	{"img_compression_level", refuseInteger},
	{"img_hv_requested_version", refuseVersionPredicate},
	{"img_hv_type", refuseHypervisorType},
	{"img_config_drive", oneOf("optional", "mandatory")},
	{"img_version", refuseInteger},
	{"img_signature_hash_method", oneOf("SHA-224", "SHA-256", "SHA-384", "SHA-512")},
	{"img_signature_key_type", oneOf("DSA", "ECC_SECP384R1", "ECC_SECP521R1", "ECC_SECT409K1",
		"ECC_SECT409R1", "ECC_SECT571K1", "ECC_SECT571R1", "RSA-PSS")},
	{"os_secure_boot", oneOf("required", "disabled", "optional")},
	{"os_type", refuseOSType},
}

const firstPropertyAfterNodes = "hw_pci_numa_affinity_policy"

// legacyImageProperties are the older names, which Nova reads first.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L660-L702
var legacyImageProperties = []imageProperty{
	{"architecture", refuseArchitecture},
	{"vmware_image_version", refuseInteger},
	{"xenapi_device_id", refuseInteger},
	{"xenapi_image_compression_level", refuseInteger},
	{"vm_mode", refuseVMMode},
	{"hypervisor_version_requires", refuseVersionPredicate},
	{"hypervisor_type", refuseHypervisorType},
	{"vmware_adaptertype", refuseAdapterType},
}

// checkImageProperties refuses an image whose properties Nova cannot read.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L365-L374
func (c guestConstraints) checkImageProperties() error {
	for _, property := range slices.Concat(legacyImageProperties, typedImageProperties) {
		if property.name == firstPropertyAfterNodes {
			if _, _, err := c.imageNodes(); err != nil {
				return err
			}
		}
		value, ok := c.properties[property.name]
		if !ok {
			continue
		}
		if message := property.refuse(value); message != "" {
			return createError(ErrImageMetadata, "Invalid image metadata. Error: %s", message)
		}
	}
	return nil
}

// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L409-L415
func oneOf(allowed ...string) func(string) string {
	return func(value string) string {
		if slices.Contains(allowed, value) {
			return ""
		}
		return "Field value " + value + " is invalid"
	}
}

var (
	refuseDiskBus  = oneOf("fdc", "ide", "sata", "scsi", "usb", "virtio", "xen", "lxc", "uml")
	knownSCSIModel = oneOf(
		"buslogic", "ibmvscsi", "lsilogic", "lsisas1068", "lsisas1078", "virtio-scsi", "vmpvscsi",
		"lsilogicsas", "paravirtual")
	knownVIFModel = oneOf(
		"virtio", "ne2k_pci", "pcnet", "rtl8139", "e1000", "e1000e", "netfront", "spapr-vlan", "lan9118",
		"sriov", "vmxnet", "vmxnet3", "igb",
		"virtuale1000", "virtuale1000e", "virtualpcnet32", "virtualsriovethernetcard", "virtualvmxnet",
		"virtualvmxnet3")
	knownOSType = oneOf("linux", "windows")

	vmModes         = []string{"hvm", "xen", "uml", "exe", "pv", "hv", "baremetal"}
	hypervisorTypes = []string{
		"baremetal", "bhyve", "docker", "fake", "hyperv", "ironic", "kqemu", "kvm", "lxc", "lxd", "openvz",
		"parallels", "phyp", "qemu", "test", "uml", "vbox", "vz", "vmware", "xen", "zvm", "prsm", "xapi",
	}

	versionPredicate = regexp.MustCompile(`^\s*(?:<=|>=|<|>|!=|==)\s*(\S+)\s*$`)
	// packageVersion is the version syntax of PEP 440, which Python's packaging reads.
	packageVersion = regexp.MustCompile(`(?i)^v?(?:\d+!)?\d+(?:\.\d+)*` +
		`(?:[-_.]?(?:alpha|a|beta|b|preview|pre|c|rc)[-_.]?\d*)?` +
		`(?:-\d+|[-_.]?(?:post|rev|r)[-_.]?\d*)?(?:[-_.]?dev[-_.]?\d*)?` +
		`(?:\+[a-z0-9]+(?:[-_.][a-z0-9]+)*)?$`)
)

func refuseSCSIModel(value string) string { return knownSCSIModel(strings.ToLower(value)) }

func refuseVIFModel(value string) string { return knownVIFModel(strings.ToLower(value)) }

func refuseOSType(value string) string { return knownOSType(strings.ToLower(value)) }

// refuseAdapterType reads the VMware adapter as a SCSI model unless it is IDE.
func refuseAdapterType(value string) string {
	if value == "" || value == "ide" {
		return ""
	}
	return refuseSCSIModel(value)
}

func refuseInteger(value string) string {
	if _, ok := pythonInt(value); ok {
		return ""
	}
	return "invalid literal for int() with base 10: " + pythontext.Repr(value)
}

func refuseArchitecture(value string) string {
	if knownArchitecture(value) {
		return ""
	}
	return "Architecture name '" + value + "' is not valid"
}

func refuseVMMode(value string) string {
	if slices.Contains(vmModes, strings.ToLower(value)) {
		return ""
	}
	return "Virtual machine mode '" + value + "' is not valid"
}

func refuseHypervisorType(value string) string {
	if slices.Contains(hypervisorTypes, strings.ToLower(value)) {
		return ""
	}
	return "Hypervisor virt type '" + value + "' is not valid"
}

// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L370-L386
func refuseVersionPredicate(value string) string {
	for _, predicate := range strings.Split(value, ",") {
		match := versionPredicate.FindStringSubmatch(predicate)
		if match == nil || !packageVersion.MatchString(match[1]) {
			return "Version " + value + " is not a valid predicate in field img_hv_requested_version"
		}
	}
	return ""
}
