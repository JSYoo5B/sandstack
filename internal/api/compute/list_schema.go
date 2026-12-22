package compute

import (
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const hostnameFilterVersion = 90

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L574-L733
var (
	joinedTableParameters = []string{
		"block_device_mapping", "services", "metadata", "system_metadata", "info_cache", "security_groups",
		"pci_devices",
	}

	regexListParameters = []string{
		"kernel_id", "ramdisk_id", "hostname", "key_name", "power_state", "node", "flavor", "reservation_id",
		"launched_at", "terminated_at", "availability_zone", "name", "display_name", "description",
		"display_description", "locked_by", "root_device_name", "config_drive", "access_ip_v4", "access_ip_v6",
		"auto_disk_config", "progress", "ip", "ip6", "created_at", "tags", "tags-any", "not-tags", "not-tags-any",
	}

	unsupportedListFilters = []string{
		"launch_index", "image_ref", "kernel_id", "ramdisk_id", "hostname", "host", "node", "reservation_id",
		"display_name", "description", "display_description", "locked_by", "uuid", "root_device_name",
		"access_ip_v4", "access_ip_v6", "auto_disk_config", "soft_deleted",
	}

	ignoredSortKeys = []string{
		"architecture", "cell_name", "cleaned", "default_ephemeral_device", "default_swap_device", "deleted",
		"deleted_at", "disable_terminate", "ephemeral_gb", "ephemeral_key_uuid", "id", "key_data", "launched_on",
		"locked", "memory_mb", "os_type", "reservation_id", "root_gb", "shutdown_terminate", "user_data", "vcpus",
		"vm_mode",
	}

	sortableKeys = []string{
		"access_ip_v4", "access_ip_v6", "auto_disk_config", "availability_zone", "config_drive", "created_at",
		"display_description", "display_name", "host", "hostname", "image_ref", "instance_type_id", "kernel_id",
		"key_name", "launch_index", "launched_at", "locked_by", "node", "power_state", "progress", "project_id",
		"ramdisk_id", "root_device_name", "task_state", "terminated_at", "updated_at", "user_id", "uuid", "vm_state",
	}

	adminSortKeys = []string{"host", "node"}
)

func serverListParameters(version microversion) []string {
	names := slices.Concat(joinedTableParameters, regexListParameters[:len(regexListParameters)-4], []string{
		"user_id", "project_id", "tenant_id", "image", "vm_state", "task_state", "host", "uuid", "launch_index",
		"image_ref", "sort_key", "sort_dir", "all_tenants", "soft_deleted", "deleted", "status", "changes-since",
		"limit", "marker",
	})
	if version.atLeast(serverTagsMicroversion) {
		names = append(names, "tags", "tags-any", "not-tags", "not-tags-any")
	}
	if version.atLeast(changesBeforeMicroversion) {
		names = append(names, "changes-before")
	}
	if version.atLeast(lockedReasonVersion) {
		names = append(names, "locked")
	}
	return names
}

func ignoredSortKeysAt(version microversion) []string {
	if !version.atLeast(lockedReasonVersion) {
		return ignoredSortKeys
	}
	return slices.DeleteFunc(slices.Clone(ignoredSortKeys), func(key string) bool { return key == "locked" })
}

func validSortKeys(version microversion) []string {
	switch {
	case version.atLeast(apiCleanupVersion):
		return append([]string{"locked"}, sortableKeys...)
	case version.atLeast(lockedReasonVersion):
		return slices.Concat([]string{"locked"}, sortableKeys, ignoredSortKeysAt(version))
	}
	return slices.Concat(sortableKeys, ignoredSortKeys)
}

func sortKeyFault(values []string, version microversion) string {
	valid := validSortKeys(version)
	for _, value := range values {
		if !slices.Contains(valid, value) {
			quoted := make([]string, len(valid))
			for i, key := range valid {
				quoted[i] = pythonRepr(key)
			}
			return "Invalid input for query parameters sort_key. Value: " + value + ". " + pythonRepr(value) +
				" is not one of [" + strings.Join(quoted, ", ") + "]"
		}
	}
	return ""
}

// serverSort returns the order Nova applies to the requested keys and
// directions, and the admin-only key among them.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L143-L173
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1606-L1626
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/instance_list.py#L27-L44
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/utils.py#L52-L128
func serverSort(keys, directions []string, version microversion) (order []app.SortKey, adminKey, fault string) {
	if len(keys) == 0 && len(directions) == 0 {
		return nil, "", ""
	}
	if len(keys) == 0 {
		keys = []string{"created_at"}
	}
	if len(directions) == 0 {
		directions = []string{"desc"}
	}
	keys, directions = slices.Clone(keys), slices.Clone(directions)
	for i := range directions {
		directions[i] = strings.TrimSpace(directions[i])
	}
	ignored := ignoredSortKeysAt(version)
	for _, key := range slices.Clone(keys) {
		index := slices.Index(keys, key)
		if slices.Contains(ignored, key) {
			if len(directions) > index {
				directions = slices.Delete(directions, index, index+1)
			}
			keys = slices.Delete(keys, index, index+1)
		} else if adminKey == "" && slices.Contains(adminSortKeys, key) {
			adminKey = key
		}
	}
	if len(keys) == 0 {
		return nil, adminKey, ""
	}
	if !slices.Contains(keys, "uuid") {
		keys, directions = append(keys, "uuid"), append(directions, "asc")
	}
	for _, direction := range directions {
		if direction != "asc" && direction != "desc" {
			return nil, adminKey, "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'"
		}
	}
	if len(directions) > len(keys) {
		return nil, adminKey, "Invalid input received: Sort direction size exceeds sort key size"
	}
	order = make([]app.SortKey, len(keys))
	for i, key := range keys {
		direction := directions[0]
		if i < len(directions) {
			direction = directions[i]
		}
		order[i] = app.SortKey{Column: key, Descending: direction == "desc"}
	}
	return order, adminKey, ""
}
