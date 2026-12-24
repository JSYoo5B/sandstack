package compute

import (
	"bytes"
	"encoding/json"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const (
	pinnedZoneVersion       = 96
	pinnedZoneUpdateVersion = 104
	schedulerHintsVersion   = 100
)

type viewField struct {
	key   string
	value any
}

type fieldedView struct {
	base   any
	fields []viewField
}

func versionedView(base any, fields []viewField) any {
	if len(fields) == 0 {
		return base
	}
	return fieldedView{base: base, fields: fields}
}

func (v fieldedView) MarshalJSON() ([]byte, error) {
	base, err := json.Marshal(v.base)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write(bytes.TrimSuffix(base, []byte("}")))
	for i, field := range v.fields {
		if i > 0 || len(base) > 2 {
			out.WriteByte(',')
		}
		key, err := json.Marshal(field.key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(field.value)
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L434
func mutationFields(server appcompute.ServerDetail, view serverView) []viewField {
	version := view.version
	var fields []viewField
	if version.atLeast(9) {
		fields = append(fields, viewField{key: "locked", value: server.Locked})
	}
	if version.atLeast(19) {
		fields = append(fields, viewField{key: "description", value: server.Description})
	}
	if version.atLeast(serverTagsMicroversion) {
		fields = append(fields, viewField{key: "tags", value: nonNilTags(server.Tags)})
	}
	if version.atLeast(trustedCertsMicroversion) {
		var certs []string
		if len(server.TrustedCerts) > 0 {
			certs = server.TrustedCerts
		}
		fields = append(fields, viewField{key: trustedCertsField, value: certs})
	}
	if view.serverGroups {
		groups := server.ServerGroups
		if groups == nil {
			groups = []string{}
		}
		fields = append(fields, viewField{key: "server_groups", value: groups})
	}
	if version.atLeast(lockedReasonVersion) {
		fields = append(fields, viewField{key: "locked_reason", value: lockedReason(server.LockedReason)})
	}
	if version.atLeast(pinnedZoneVersion) {
		fields = append(fields, viewField{key: "pinned_availability_zone", value: pinnedZone(server.RequestedZone)})
	}
	if version.atLeast(schedulerHintsVersion) {
		fields = append(fields, viewField{key: "scheduler_hints", value: schedulerHints(server.SchedulerHints)})
	}
	return fields
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L389-L424
func hostFields(server appcompute.ServerDetail) []viewField {
	var host *string
	if server.Placed {
		name := appcompute.ComputeHost
		host = &name
	}
	return []viewField{
		{key: "OS-EXT-SRV-ATTR:host", value: host},
		{key: "OS-EXT-SRV-ATTR:instance_name", value: appcompute.InstanceName(server.Server)},
		{key: "OS-EXT-SRV-ATTR:hypervisor_hostname", value: host},
	}
}

func extendedFields(server appcompute.ServerDetail, view serverView) []viewField {
	var rootDevice *string
	if !server.LaunchedAt.IsZero() {
		device := server.RootDevice()
		rootDevice = &device
	}
	kernelID, ramdiskID := appcompute.KernelImages(server.ImageMeta)
	fields := []viewField{
		{key: "OS-EXT-SRV-ATTR:hostname", value: appcompute.Hostname(server.Server)},
		{key: "OS-EXT-SRV-ATTR:kernel_id", value: kernelID},
		{key: "OS-EXT-SRV-ATTR:launch_index", value: server.LaunchIndex},
		{key: "OS-EXT-SRV-ATTR:ramdisk_id", value: ramdiskID},
		{key: "OS-EXT-SRV-ATTR:reservation_id", value: appcompute.ReservationID(server.Server)},
		{key: "OS-EXT-SRV-ATTR:root_device_name", value: rootDevice},
	}
	if !view.rebuilding {
		fields = append(fields, viewField{key: "OS-EXT-SRV-ATTR:user_data", value: server.UserData})
	}
	return fields
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L230-L245
func pinnedZone(zone string) *string {
	if zone == "" {
		return nil
	}
	return &zone
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L247-L261
func schedulerHints(hints map[string][]string) map[string][]string {
	if hints == nil {
		return map[string][]string{}
	}
	return hints
}
