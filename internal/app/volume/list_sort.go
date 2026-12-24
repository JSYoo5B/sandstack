package volume

import (
	"cmp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// SortTerm orders a list by one Cinder database column.
type SortTerm struct {
	Column     string
	Descending bool
}

// SortOrder lists sort terms by precedence. Items equal under every term are
// ordered by ascending ID.
type SortOrder []SortTerm

var (
	SortIDAscending         = SortOrder{{Column: "id"}, {Column: "created_at"}}
	SortCreatedAtAscending  = SortOrder{{Column: "created_at"}, {Column: "id"}}
	SortCreatedAtDescending = SortOrder{{Column: "created_at", Descending: true}, {Column: "id", Descending: true}}
	SortNameAscending       = SortOrder{{Column: "display_name"}, {Column: "created_at"}, {Column: "id"}}
	SortNameDescending      = SortOrder{
		{Column: "display_name", Descending: true},
		{Column: "created_at", Descending: true},
		{Column: "id", Descending: true},
	}
)

// NewSortOrder checks the directions and appends Cinder's default sort keys.
// The column names are checked when a list applies the order.
func NewSortOrder(keys, directions []string) (SortOrder, error) {
	keys, directions, err := cinderSortOrder(keys, directions)
	if err != nil {
		return nil, err
	}
	order := make(SortOrder, len(keys))
	for i, key := range keys {
		order[i] = SortTerm{Column: key, Descending: directions[i] == "desc"}
	}
	return order, nil
}

type sortColumns[T any] map[string]func(a, b T) int

func newSortColumns[T any](modeled sortColumns[T], unmodeled ...string) sortColumns[T] {
	for _, column := range unmodeled {
		modeled[column] = func(T, T) int { return 0 }
	}
	return modeled
}

func (columns sortColumns[T]) check(order SortOrder) error {
	if slices.ContainsFunc(order, func(term SortTerm) bool { return columns[term.Column] == nil }) {
		return ErrInvalidSortKey
	}
	return nil
}

func (columns sortColumns[T]) compare(a, b T, order SortOrder) int {
	for _, term := range order {
		result := columns[term.Column](a, b)
		if term.Descending {
			result = -result
		}
		if result != 0 {
			return result
		}
	}
	return columns["id"](a, b)
}

func byText[T any](field func(T) string) func(a, b T) int {
	return func(a, b T) int { return strings.Compare(field(a), field(b)) }
}

func byNumber[T any](field func(T) int) func(a, b T) int {
	return func(a, b T) int { return cmp.Compare(field(a), field(b)) }
}

func byNullable[T any](field func(T) domain.NullableText) func(a, b T) int {
	return func(a, b T) int { return compareNames(field(a), field(b)) }
}

func compareNames(a, b domain.NullableText) int {
	if a.Valid != b.Valid {
		if a.Valid {
			return 1
		}
		return -1
	}
	return strings.Compare(a.Value, b.Value)
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

var volumeSortColumns = newSortColumns(sortColumns[domain.Volume]{
	"id":                  byText(func(v domain.Volume) string { return v.ID }),
	"created_at":          func(a, b domain.Volume) int { return a.CreatedAt.Compare(b.CreatedAt) },
	"updated_at":          func(a, b domain.Volume) int { return a.UpdatedAt.Compare(b.UpdatedAt) },
	"display_name":        byNullable(func(v domain.Volume) domain.NullableText { return v.Name }),
	"display_description": byNullable(func(v domain.Volume) domain.NullableText { return v.Description }),
	"size":                byNumber(func(v domain.Volume) int { return v.Size }),
	"status":              byText(func(v domain.Volume) string { return string(v.State) }),
	"previous_status":     byText(func(v domain.Volume) string { return string(v.PreviousState) }),
	"migration_status":    byText(func(v domain.Volume) string { return v.MigrationStatus }),
	"bootable":            byNumber(func(v domain.Volume) int { return boolRank(v.Bootable) }),
	"volume_type_id":      byText(func(v domain.Volume) string { return v.TypeID }),
	"user_id":             byText(func(v domain.Volume) string { return v.UserID }),
	"project_id":          byText(func(v domain.Volume) string { return v.ProjectID }),
	"snapshot_id":         byText(func(v domain.Volume) string { return v.SnapshotID }),
	"source_volid":        byText(func(v domain.Volume) string { return v.SourceVolumeID }),
	"encryption_key_id":   byText(func(v domain.Volume) string { return v.EncryptionKeyID }),
	"group_id":            byText(func(v domain.Volume) string { return v.GroupID }),
	"multiattach":         byNumber(func(v domain.Volume) int { return boolRank(v.Multiattach) }),
	"host":                byNumber(func(v domain.Volume) int { return boolRank(!v.Unscheduled) }),
},
	"_name_id", "ec2_id", "use_quota", "cluster_name", "availability_zone", "attach_status", "scheduled_at",
	"launched_at", "terminated_at", "provider_location", "provider_auth", "provider_geometry", "provider_id",
	"consistencygroup_id", "replication_status", "replication_extended_status",
	"replication_driver_data", "service_uuid", "shared_targets", "deleted_at", "deleted",
)

var snapshotSortColumns = newSortColumns(sortColumns[domain.Snapshot]{
	"id":                  byText(func(s domain.Snapshot) string { return s.ID }),
	"created_at":          func(a, b domain.Snapshot) int { return a.CreatedAt.Compare(b.CreatedAt) },
	"updated_at":          func(a, b domain.Snapshot) int { return a.UpdatedAt.Compare(b.UpdatedAt) },
	"display_name":        byNullable(func(s domain.Snapshot) domain.NullableText { return s.Name }),
	"display_description": byNullable(func(s domain.Snapshot) domain.NullableText { return s.Description }),
	"volume_size":         byNumber(func(s domain.Snapshot) int { return s.Size }),
	"status":              byText(func(s domain.Snapshot) string { return string(s.State) }),
	"progress":            byText(func(s domain.Snapshot) string { return s.Progress }),
	"user_id":             byText(func(s domain.Snapshot) string { return s.UserID }),
	"project_id":          byText(func(s domain.Snapshot) string { return s.ProjectID }),
	"volume_id":           byText(func(s domain.Snapshot) string { return s.VolumeID }),
	"group_snapshot_id":   byText(func(s domain.Snapshot) string { return s.GroupSnapshotID }),
},
	"use_quota", "cgsnapshot_id", "scheduled_at", "encryption_key_id", "volume_type_id",
	"provider_location", "provider_id", "provider_auth", "deleted_at", "deleted",
)

var backupSortColumns = newSortColumns(sortColumns[domain.Backup]{
	"id":                    byText(func(b domain.Backup) string { return b.ID }),
	"created_at":            func(a, b domain.Backup) int { return a.CreatedAt.Compare(b.CreatedAt) },
	"updated_at":            func(a, b domain.Backup) int { return a.UpdatedAt.Compare(b.UpdatedAt) },
	"data_timestamp":        func(a, b domain.Backup) int { return a.DataTimestamp.Compare(b.DataTimestamp) },
	"display_name":          byNullable(func(b domain.Backup) domain.NullableText { return b.Name }),
	"display_description":   byNullable(func(b domain.Backup) domain.NullableText { return b.Description }),
	"container":             byNullable(func(b domain.Backup) domain.NullableText { return b.Container }),
	"size":                  byNumber(func(b domain.Backup) int { return b.Size }),
	"num_dependent_backups": byNumber(func(b domain.Backup) int { return b.DependentBackups }),
	"status":                byText(func(b domain.Backup) string { return string(b.State) }),
	"fail_reason":           byText(func(b domain.Backup) string { return b.FailReason }),
	"availability_zone":     byText(func(b domain.Backup) string { return b.AvailabilityZone }),
	"user_id":               byText(func(b domain.Backup) string { return b.UserID }),
	"project_id":            byText(func(b domain.Backup) string { return b.ProjectID }),
	"volume_id":             byText(func(b domain.Backup) string { return b.VolumeID }),
	"snapshot_id":           byText(func(b domain.Backup) string { return b.SnapshotID }),
	"parent_id":             byText(func(b domain.Backup) string { return b.ParentID }),
	"restore_volume_id":     byText(func(b domain.Backup) string { return b.RestoreVolumeID }),
},
	"host", "service_metadata", "service", "object_count", "temp_volume_id", "temp_snapshot_id",
	"encryption_key_id", "deleted_at", "deleted",
)
