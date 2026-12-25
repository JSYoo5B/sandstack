package volume

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// recordFields reads the fields of an imported record as Cinder's backup
// object does. The first field it cannot read fails the whole import.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/backup.py#L51-L90
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L238-L598
type recordFields struct {
	values map[string]any
	err    error
}

func readBackupRecord(backup domain.Backup, values map[string]any) (domain.Backup, error) {
	fields := &recordFields{values: values}
	fields.refuseDerived()

	backup.VolumeID = fields.identifier("volume_id", backup.VolumeID)
	backup.SnapshotID = fields.text("snapshot_id").Value
	backup.ParentID = fields.text("parent_id").Value
	backup.RestoreVolumeID = fields.text("restore_volume_id").Value
	backup.Name = fields.text("display_name")
	backup.Description = fields.text("display_description")
	backup.Container = fields.text("container")
	backup.Metadata = fields.metadata()
	backup.Size = fields.integer("size")
	backup.ObjectCount = fields.integer("object_count")
	backup.DependentBackups = fields.integer("num_dependent_backups")
	backup.DataTimestamp = fields.time("data_timestamp", backup.DataTimestamp)
	backup.CreatedAt = fields.time("created_at", backup.CreatedAt)
	backup.Source = importedSource(fields.text("service_metadata"))

	// SandStack does not keep these, but Cinder must be able to read them.
	fields.text("temp_volume_id")
	fields.text("temp_snapshot_id")
	fields.text("encryption_key_id")
	fields.time("updated_at", backup.UpdatedAt)

	return backup, fields.err
}

func (f *recordFields) refuse(name string) {
	if f.err == nil {
		f.err = fmt.Errorf("backup record field %s cannot be read", name)
	}
}

// refuseDerived refuses the names that the object computes or loads itself.
func (f *recordFields) refuseDerived() {
	for _, name := range []string{"is_incremental", "has_dependent_backups"} {
		if _, given := f.values[name]; given {
			f.refuse(name)
		}
	}
	if f.values["parent"] != nil {
		f.refuse("parent")
	}
}

func (f *recordFields) text(name string) domain.NullableText {
	value := f.values[name]
	if value == nil {
		return domain.NullableText{}
	}
	text, ok := recordText(value)
	if !ok {
		f.refuse(name)
	}
	return domain.NullableText{Value: text, Valid: true}
}

// identifier takes any value but null, as the object's UUID field does.
func (f *recordFields) identifier(name, fallback string) string {
	value, given := f.values[name]
	if !given {
		return fallback
	}
	if value == nil {
		f.refuse(name)
	}
	if text, ok := recordText(value); ok {
		return text
	}
	return pythontext.ValueRepr(value)
}

func (f *recordFields) integer(name string) int {
	value := f.values[name]
	if value == nil {
		return 0
	}
	number, ok := RecordInteger(value)
	if !ok {
		f.refuse(name)
	}
	return number
}

func (f *recordFields) time(name string, fallback time.Time) time.Time {
	value, given := f.values[name]
	switch text := value.(type) {
	case nil:
		if given {
			return time.Time{}
		}
		return fallback
	case string:
		at, err := isotime.Parse(text)
		if err != nil {
			f.refuse(name)
		}
		return at
	default:
		f.refuse(name)
		return fallback
	}
}

// metadata refuses null too: the object takes it, but saving it fails.
func (f *recordFields) metadata() map[string]string {
	metadata := map[string]string{}
	value, given := f.values["metadata"]
	if !given {
		return metadata
	}
	entries, ok := value.(map[string]any)
	if !ok {
		f.refuse("metadata")
	}
	for key, entry := range entries {
		text, ok := recordText(entry)
		if !ok {
			f.refuse("metadata")
		}
		metadata[key] = text
	}
	return metadata
}

func recordText(value any) (string, bool) {
	switch given := value.(type) {
	case string:
		return given, true
	case bool, json.Number:
		return pythontext.ValueRepr(given), true
	default:
		return "", false
	}
}

// RecordInteger converts a decoded JSON value as Python's int does.
func RecordInteger(value any) (int, bool) {
	switch given := value.(type) {
	case bool:
		if given {
			return 1, true
		}
		return 0, true
	case json.Number:
		if number, err := strconv.Atoi(given.String()); err == nil {
			return number, true
		}
		number, err := given.Float64()
		if err != nil || math.Abs(number) >= math.MaxInt64 {
			return 0, false
		}
		return int(number), true
	case string:
		number, ok := integers.ParseASCII(given)
		if !ok || !number.IsInt64() {
			return 0, false
		}
		return int(number.Int64()), true
	default:
		return 0, false
	}
}
