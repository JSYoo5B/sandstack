package compute

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs/validators.py#L31-L61
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs/base.py#L60-L120
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/tests/unit/api/validation/extra_specs/test_validators.py
func TestFlavorExtraSpecValidationFollowsNovaRegistry(t *testing.T) {
	for _, test := range []struct {
		name, value, message string
	}{
		{"hw:cpu_policy", "dedicated", ""},
		{"hw:cpu_policy", "foo", "Validation failed; 'foo' is not one of: dedicated, shared, mixed."},
		{"hw:numa_nodes", " +0_2 ", ""},
		{"hw:numa_nodes", "٣", ""},
		{"hw:numa_nodes", "0", "Validation failed; '0' is less than the min value of '1'."},
		{"hw:numa_nodes", "-00", "Validation failed; '0' is less than the min value of '1'."},
		{"hw:numa_nodes", "1.5", "Validation failed; '1.5' is not a valid integer value."},
		{"hw:redirected_usb_ports", "16", "Validation failed; '16' is greater than the max value of '15'."},
		{"hw:mem_encryption", " YES\x1c", ""},
		{"hw:mem_encryption", "yep", "Validation failed; 'yep' is not a valid boolean-like value."},
		{"hw:mem_page_size", "2MiB", ""},
		{"hw:mem_page_size", "2MiB\n", "Validation failed; '2MiB\n' is not of the format " +
			"'(large|small|any|\\d+([kKMGT]i?)?(b|bit|B)?)'."},
		{"hw:numa_cpus.0", "^0,٢-3", ""},
		{"hw:numa_cpusX12", "0-1", ""},
		{"hw:numa_cpus.0", "0-", "Validation failed; '0-' is not of the format " +
			"'\\^?\\d+((-\\d+)?(,\\^?\\d+(-\\d+)?)?)*'."},
		{"hw:numa_mem.1", "0", "Validation failed; '0' is less than the min value of '1'."},
		{"pci_passthrough:alias", "a:1 ,\u3000b:2", ""},
		{"pci_passthrough:alias", "a", "Validation failed; 'a' is not of the format " +
			"'[^:]+:\\d+(?:\\s*,\\s*[^:]+:\\d+)*'."},
		{"hw:tpm_version", "2.0", ""},
		{"hw:foo", "1", "Validation failed; extra spec 'hw:foo' does not appear to be a valid extra spec."},
		{"hw:cpu_policy\n", "dedicated",
			"Validation failed; extra spec 'hw:cpu_policy\n' does not appear to be a valid extra spec."},
		{"resources:VCPU", "1", ""},
		{"resources_group-1:CUSTOM_GPU", "x", "Validation failed; 'x' is not a valid integer value."},
		{"resources1:FOO", "1", "Validation failed; extra spec 'resources1:FOO' does not appear to be a valid extra spec."},
		{"trait:HW_CPU_X86_AVX2", "required", ""},
		{"trait1:CUSTOM_FOO", "optional", "Validation failed; 'optional' is not one of: required, forbidden."},
		{"trait:HW_CPU_X86_UNKNOWN", "required",
			"Validation failed; extra spec 'trait:HW_CPU_X86_UNKNOWN' does not appear to be a valid extra spec."},
		{"capabilities:cpu_info:arch", "x86_64", ""},
		{"capabilities:boot_mode", "bios", ""},
		{"capabilities:a:b", "1", "Validation failed; extra spec 'capabilities:a:b' does not appear to be a valid extra spec."},
		{"aggregate_instance_extra_specs:ssd", "<in> true", ""},
		{"quota:cpu_reservation", "-5", ""},
		{"quota:vif_shares_level", "custom", ""},
		{"group_policy", "both", "Validation failed; 'both' is not one of: isolate, none."},
		{"hide_hypervisor_id", "true", ""},
		{"unknown", "anything", ""},
		{"vendor:key", "anything", ""},
		{"hw_rngfoo:x", "1", ""},
	} {
		t.Run(test.name+"="+test.value, func(t *testing.T) {
			message, ok := validateFlavorExtraSpec(test.name, test.value)

			require.Equal(t, test.message == "", ok, "%s", message)
			assert.Equal(t, test.message, message)
		})
	}
}

func TestFlavorExtraSpecRegistryCountsNovaValidators(t *testing.T) {
	registry := extraSpecRegistryOf()

	assert.Len(t, registry.validators, 1+1+46+37+3+1+2+1+1+31+22+378+2)
	assert.Len(t, registry.namespaces, 12)
}
