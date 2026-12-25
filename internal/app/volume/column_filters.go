package volume

import (
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// ColumnMatch is an administrator filter on one Cinder database column. Like
// selects a substring match, Null selects an unset column, and Any replaces
// Value with a list of accepted values.
type ColumnMatch struct {
	Column string
	Value  string
	Any    []string
	Like   bool
	Null   bool
	Host   bool
}

type columnText[T any] map[string]func(T) (string, bool)

func (columns columnText[T]) matches(item T, filters []ColumnMatch) bool {
	for _, filter := range filters {
		value, set := columns[filter.Column](item)
		switch {
		case filter.Null:
			if set {
				return false
			}
		case !set:
			return false
		case filter.Any != nil:
			if !slices.Contains(filter.Any, value) {
				return false
			}
		case filter.Host:
			if !matchesHost(value, filter.Value) {
				return false
			}
		case filter.Like && !strings.Contains(value, filter.Value):
			return false
		case !filter.Like && value != filter.Value:
			return false
		}
	}
	return true
}

func matchesHost(host, value string) bool {
	switch {
	case host == value:
		return true
	case strings.Contains(value, "#"):
		return false
	case strings.HasPrefix(host, value+"#"):
		return true
	}
	return !strings.Contains(value, "@") && strings.HasPrefix(host, value+"@")
}

func textColumn[T any](field func(T) string) func(T) (string, bool) {
	return func(item T) (string, bool) { return field(item), field(item) != "" }
}

func nullableColumn[T any](field func(T) domain.NullableText) func(T) (string, bool) {
	return func(item T) (string, bool) { return field(item).Value, field(item).Valid }
}

var volumeTextColumns = columnText[domain.Volume]{
	"id":                  textColumn(func(v domain.Volume) string { return v.ID }),
	"user_id":             textColumn(func(v domain.Volume) string { return v.UserID }),
	"project_id":          textColumn(func(v domain.Volume) string { return v.ProjectID }),
	"volume_type_id":      textColumn(func(v domain.Volume) string { return v.TypeID }),
	"display_name":        nullableColumn(func(v domain.Volume) domain.NullableText { return v.Name }),
	"display_description": nullableColumn(func(v domain.Volume) domain.NullableText { return v.Description }),
	"snapshot_id":         textColumn(func(v domain.Volume) string { return v.SnapshotID }),
	"source_volid":        textColumn(func(v domain.Volume) string { return v.SourceVolumeID }),
	"encryption_key_id":   textColumn(func(v domain.Volume) string { return v.EncryptionKeyID }),
	"status":              textColumn(func(v domain.Volume) string { return string(v.State) }),
	"migration_status":    textColumn(func(v domain.Volume) string { return v.MigrationStatus }),
	"availability_zone":   textColumn(VolumeAvailabilityZone),
	"host": textColumn(func(v domain.Volume) string {
		if v.Unscheduled {
			return ""
		}
		return VolumeHost
	}),
}

var snapshotTextColumns = columnText[domain.Snapshot]{
	"id":         textColumn(func(s domain.Snapshot) string { return s.ID }),
	"user_id":    textColumn(func(s domain.Snapshot) string { return s.UserID }),
	"project_id": textColumn(func(s domain.Snapshot) string { return s.ProjectID }),
	"volume_id":  textColumn(func(s domain.Snapshot) string { return s.VolumeID }),
	"group_snapshot_id": nullableColumn(func(s domain.Snapshot) domain.NullableText {
		return domain.NullableText{Value: s.GroupSnapshotID, Valid: s.GroupSnapshotID != ""}
	}),
	"display_name":        nullableColumn(func(s domain.Snapshot) domain.NullableText { return s.Name }),
	"display_description": nullableColumn(func(s domain.Snapshot) domain.NullableText { return s.Description }),
	"status":              textColumn(func(s domain.Snapshot) string { return string(s.State) }),
	"progress":            textColumn(func(s domain.Snapshot) string { return s.Progress }),
	"volume_size":         textColumn(func(s domain.Snapshot) string { return strconv.Itoa(s.Size) }),
}

var backupTextColumns = columnText[domain.Backup]{
	"id":                  textColumn(func(b domain.Backup) string { return b.ID }),
	"user_id":             textColumn(func(b domain.Backup) string { return b.UserID }),
	"project_id":          textColumn(func(b domain.Backup) string { return b.ProjectID }),
	"volume_id":           textColumn(func(b domain.Backup) string { return b.VolumeID }),
	"snapshot_id":         textColumn(func(b domain.Backup) string { return b.SnapshotID }),
	"parent_id":           textColumn(func(b domain.Backup) string { return b.ParentID }),
	"display_name":        nullableColumn(func(b domain.Backup) domain.NullableText { return b.Name }),
	"display_description": nullableColumn(func(b domain.Backup) domain.NullableText { return b.Description }),
	"container":           nullableColumn(func(b domain.Backup) domain.NullableText { return b.Container }),
	"status":              textColumn(func(b domain.Backup) string { return string(b.State) }),
	"availability_zone":   textColumn(func(b domain.Backup) string { return b.AvailabilityZone }),
	"fail_reason":         textColumn(func(b domain.Backup) string { return b.FailReason }),
	"restore_volume_id":   textColumn(func(b domain.Backup) string { return b.RestoreVolumeID }),
	"size":                textColumn(func(b domain.Backup) string { return strconv.Itoa(b.Size) }),
}

// HasFilterColumn reports whether a list of the resource can match the column.
func HasFilterColumn(resource, column string) bool {
	switch resource {
	case "volume":
		return volumeTextColumns[column] != nil
	case "snapshot":
		return snapshotTextColumns[column] != nil
	case "backup":
		return backupTextColumns[column] != nil
	}
	return false
}
