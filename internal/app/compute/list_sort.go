package compute

import (
	"cmp"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// SortKey orders a server list by one instance column.
type SortKey struct {
	Column     string
	Descending bool
}

func (o PageOptions) compare(a, b domain.Server) int {
	if len(o.Sort) == 0 {
		return compareListedServers(a, b)
	}
	for _, key := range o.Sort {
		order := compareServerColumn(key.Column, a, b)
		if key.Descending {
			order = -order
		}
		if order != 0 {
			return order
		}
	}
	return 0
}

// compareServerColumn treats columns that hosted servers never vary as equal,
// and orders a missing value first.
func compareServerColumn(column string, a, b domain.Server) int {
	switch column {
	case "created_at":
		return a.CreatedAt.Compare(b.CreatedAt)
	case "updated_at":
		return a.UpdatedAt.Compare(b.UpdatedAt)
	case "launched_at":
		return a.LaunchedAt.Compare(b.LaunchedAt)
	case "terminated_at":
		return a.TerminatedAt.Compare(b.TerminatedAt)
	case "locked":
		return compareBool(a.Locked, b.Locked)
	case "host", "node":
		return compareBool(a.Placed, b.Placed)
	case "launch_index":
		return cmp.Compare(a.LaunchIndex, b.LaunchIndex)
	case "instance_type_id":
		return cmp.Compare(a.Flavor.InternalID, b.Flavor.InternalID)
	}
	return strings.Compare(serverSortText(column, a), serverSortText(column, b))
}

func serverSortText(column string, server domain.Server) string {
	vmState, _, taskState := ServerStates(server)
	switch column {
	case "uuid":
		return server.ID
	case "display_name":
		return server.Name
	case "display_description":
		if server.Description != nil {
			return *server.Description
		}
	case "hostname":
		return server.Hostname
	case "image_ref":
		return server.ImageID
	case "key_name":
		return server.KeyName
	case "locked_by":
		return server.LockedBy
	case "project_id":
		return server.ProjectID
	case "user_id":
		return server.UserID
	case "availability_zone":
		return server.AvailabilityZone
	case "config_drive":
		return configDriveValue(server)
	case "access_ip_v4":
		return server.AccessIPv4
	case "access_ip_v6":
		return server.AccessIPv6
	case "vm_state":
		return vmState
	case "task_state":
		if taskState != nil {
			return *taskState
		}
	case "power_state":
		_, power, _ := ServerStates(server)
		return string(rune('0' + power))
	}
	return ""
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
