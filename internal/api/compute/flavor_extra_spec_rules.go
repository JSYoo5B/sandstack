package compute

const (
	cpuMaskPattern       = `\^?\d+((-\d+)?(,\^?\d+(-\d+)?)?)*`
	resourceGroupPattern = `([a-zA-Z0-9_-]{1,64})?`
)

func extraSpecLimit(value int64) *int64 {
	return &value
}

func stringSpec(name string) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecString}
}

func enumSpec(name string, values ...string) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecString, enum: values}
}

func patternSpec(name, pattern string) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecString, pattern: pattern}
}

func booleanSpec(name string) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecBoolean}
}

func integerSpec(name string) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecInteger}
}

func minimumSpec(name string, minimum int64) extraSpecRule {
	return extraSpecRule{name: name, kind: extraSpecInteger, min: extraSpecLimit(minimum)}
}

func withParameters(rule extraSpecRule, parameters ...extraSpecParameter) extraSpecRule {
	rule.parameters = parameters
	return rule
}

func novaExtraSpecRules() []extraSpecRule {
	var rules []extraSpecRule
	for _, group := range [][]extraSpecRule{
		accelExtraSpecRules(),
		aggregateExtraSpecRules(),
		capabilityExtraSpecRules(),
		hardwareExtraSpecRules(),
		{
			booleanSpec("hw_rng:allowed"),
			minimumSpec("hw_rng:rate_bytes", 0),
			minimumSpec("hw_rng:rate_period", 0),
			minimumSpec("hw_video:ram_max_mb", 0),
			booleanSpec("hide_hypervisor_id"),
			enumSpec("group_policy", "isolate", "none"),
			enumSpec("os:secure_boot", "disabled", "required"),
			patternSpec("pci_passthrough:alias", `[^:]+:\d+(?:\s*,\s*[^:]+:\d+)*`),
		},
		quotaExtraSpecRules(),
		resourceExtraSpecRules(),
		traitExtraSpecRules(),
		{
			stringSpec("vmware:hw_version"),
			stringSpec("vmware:storage_policy"),
		},
	} {
		rules = append(rules, group...)
	}
	return rules
}

func accelExtraSpecRules() []extraSpecRule {
	return []extraSpecRule{stringSpec("accel:device_profile")}
}

func aggregateExtraSpecRules() []extraSpecRule {
	return []extraSpecRule{
		withParameters(stringSpec("aggregate_instance_extra_specs:{key}"), extraSpecParameter{"key", `.+`}),
	}
}

func capabilityExtraSpecRules() []extraSpecRule {
	var rules []extraSpecRule
	for _, capability := range []string{
		"id", "uuid", "service_id", "host", "vcpus", "memory_mb", "local_gb",
		"vcpus_used", "memory_mb_used", "local_gb_used",
		"hypervisor_type", "hypervisor_version", "hypervisor_hostname",
		"free_ram_mb", "free_disk_gb", "current_workload", "running_vms",
		"disk_available_least", "host_ip", "mapped",
		"cpu_allocation_ratio", "ram_allocation_ratio", "disk_allocation_ratio",
		"total_usable_ram_mb", "total_usable_disk_gb", "disk_mb_used",
		"free_disk_mb", "vcpus_total", "vcpus_used", "num_instances",
		"num_io_ops", "failed_builds", "aggregates", "cell_uuid", "updated",
	} {
		rules = append(rules, stringSpec("capabilities:"+capability))
	}
	for _, capability := range []string{
		"cpu_info", "metrics", "stats", "numa_topology", "supported_hv_specs",
		"pci_device_pools", "nodename", "pci_stats", "supported_instances",
		"limits", "instances",
	} {
		rules = append(rules, withParameters(stringSpec("capabilities:"+capability+"{filter}"),
			extraSpecParameter{"filter", `(:\w+)*`}))
	}
	return append(rules, withParameters(stringSpec("capabilities:{key}"),
		extraSpecParameter{"key", `[a-zA-Z0-9_.-]+`}))
}

func hardwareExtraSpecRules() []extraSpecRule {
	numaNode := extraSpecParameter{"num", `\d+`}
	return []extraSpecRule{
		booleanSpec("hw:cpu_realtime"),
		patternSpec("hw:cpu_realtime_mask", `(\^)?\d+((-\d+)?(,\^?\d+(-\d+)?)?)*`),
		booleanSpec("hw:hide_hypervisor_id"),
		enumSpec("hw:cpu_policy", "dedicated", "shared", "mixed"),
		enumSpec("hw:cpu_thread_policy", "prefer", "isolate", "require"),
		enumSpec("hw:emulator_threads_policy", "isolate", "share"),
		patternSpec("hw:cpu_dedicated_mask", cpuMaskPattern),
		patternSpec("hw:mem_page_size", `(large|small|any|\d+([kKMGT]i?)?(b|bit|B)?)`),
		booleanSpec("hw:locked_memory"),
		minimumSpec("hw:numa_nodes", 1),
		withParameters(patternSpec("hw:numa_cpus.{num}", cpuMaskPattern), numaNode),
		withParameters(minimumSpec("hw:numa_mem.{num}", 1), numaNode),
		enumSpec("hw:pci_numa_affinity_policy", "required", "preferred", "legacy", "socket"),
		minimumSpec("hw:cpu_sockets", 1),
		minimumSpec("hw:cpu_cores", 1),
		minimumSpec("hw:cpu_threads", 1),
		minimumSpec("hw:cpu_max_sockets", 1),
		minimumSpec("hw:cpu_max_cores", 1),
		minimumSpec("hw:cpu_max_threads", 1),
		booleanSpec("hw:boot_menu"),
		booleanSpec("hw:vif_multiqueue_enabled"),
		booleanSpec("hw:mem_encryption"),
		enumSpec("hw:mem_encryption_model", "amd-sev", "amd-sev-es", "amd-sev-snp", "intel-tdx"),
		patternSpec("hw:pmem", `([a-zA-Z0-9_]+(,)?)+`),
		booleanSpec("hw:pmu"),
		minimumSpec("hw:serial_port_count", 0),
		enumSpec("hw:tpm_model", "tpm-tis", "tpm-crb"),
		enumSpec("hw:tpm_version", "1.2", "2.0"),
		enumSpec("hw:tpm_secret_security", "user", "host", "deployment"),
		enumSpec("hw:watchdog_action", "none", "pause", "poweroff", "reset", "disabled"),
		enumSpec("hw:viommu_model", "intel", "smmuv3", "virtio", "auto"),
		booleanSpec("hw:virtio_packed_ring"),
		enumSpec("hw:sound_model", "sb16", "es1370", "pcspk", "ac97", "ich6", "ich9", "usb", "virtio"),
		enumSpec("hw:usb_model", "none", "nec-xhci", "qemu-xhci"),
		{
			name: "hw:redirected_usb_ports", kind: extraSpecInteger,
			min: extraSpecLimit(0), max: extraSpecLimit(15),
		},
		booleanSpec("hw:ephemeral_encryption"),
		enumSpec("hw:ephemeral_encryption_format", "plain", "luks", "luksv2"),
	}
}

func quotaExtraSpecRules() []extraSpecRule {
	var rules []extraSpecRule
	for _, key := range []string{"cpu", "memory", "disk_io", "vif"} {
		rules = append(rules,
			minimumSpec("quota:"+key+"_limit", 0),
			integerSpec("quota:"+key+"_reservation"),
			enumSpec("quota:"+key+"_shares_level", "custom", "high", "normal", "low"),
			minimumSpec("quota:"+key+"_shares_share", 0),
		)
	}
	rules = append(rules,
		minimumSpec("quota:cpu_shares", 0),
		minimumSpec("quota:cpu_period", 0),
		integerSpec("quota:cpu_quota"),
	)
	for _, stat := range []string{"read", "write", "total"} {
		for _, metric := range []string{"bytes", "iops"} {
			rules = append(rules, minimumSpec("quota:disk_"+stat+"_"+metric+"_sec", 0))
		}
	}
	for _, stat := range []string{"inbound", "outbound"} {
		for _, metric := range []string{"average", "peak", "burst"} {
			rules = append(rules, minimumSpec("quota:vif_"+stat+"_"+metric, 0))
		}
	}
	return rules
}

func resourceExtraSpecRules() []extraSpecRule {
	group := extraSpecParameter{"group", resourceGroupPattern}
	var rules []extraSpecRule
	for _, resourceClass := range standardResourceClasses {
		rules = append(rules, withParameters(integerSpec("resources{group}:"+resourceClass), group))
	}
	return append(rules, withParameters(integerSpec("resources{group}:CUSTOM_{resource}"),
		group, extraSpecParameter{"resource", `[A-Z0-9_]+`}))
}

func traitExtraSpecRules() []extraSpecRule {
	group := extraSpecParameter{"group", resourceGroupPattern}
	var rules []extraSpecRule
	for _, trait := range standardTraits {
		rules = append(rules, withParameters(enumSpec("trait{group}:"+trait, "required", "forbidden"), group))
	}
	return append(rules, withParameters(enumSpec("trait{group}:CUSTOM_{trait}", "required", "forbidden"),
		group, extraSpecParameter{"trait", `[A-Z0-9_]+`}))
}
