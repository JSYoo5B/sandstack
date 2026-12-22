package volume

import (
	"errors"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const glanceMetadataFilter = "glance_metadata"

type versionedFilter struct {
	before Version
	key    string
}

var volumeFiltersAddedLater = []versionedFilter{
	{before: Version{Major: 3, Minor: 4}, key: glanceMetadataFilter},
	{before: Version{Major: 3, Minor: 10}, key: "group_id"},
	{before: Version{Major: 3, Minor: 60}, key: "created_at"},
	{before: Version{Major: 3, Minor: 60}, key: "updated_at"},
	{before: Version{Major: 3, Minor: 65}, key: "use_quota"},
}

var snapshotFiltersAddedLater = []versionedFilter{
	{before: Version{Major: 3, Minor: 22}, key: "metadata"},
	{before: Version{Major: 3, Minor: 65}, key: "use_quota"},
}

func legacyListFilters(resource string, version Version) []string {
	var allowed []string
	var added []versionedFilter
	switch resource {
	case "volume":
		allowed, added = slices.Clone(enabledResourceFilters("volume")), volumeFiltersAddedLater
	case "snapshot":
		allowed, added = []string{"status", "volume_id", "name", "metadata"}, snapshotFiltersAddedLater
	case "backup":
		allowed = []string{"name", "status", "volume_id"}
	}
	for _, filter := range added {
		if !version.AtLeast(filter.before.Major, filter.before.Minor) {
			allowed = slices.DeleteFunc(allowed, func(key string) bool { return key == filter.key })
		}
	}
	return allowed
}

func selectListFilters(filters []queryParam, resource string, version Version) ([]queryParam, error) {
	if version.AtLeast(3, 31) {
		return rejectInvalidFilters(filters, resource)
	}
	allowed := legacyListFilters(resource, version)
	return slices.DeleteFunc(slices.Clone(filters), func(param queryParam) bool {
		return !slices.Contains(allowed, param.key)
	}), nil
}

func singleFilterValues(filters []queryParam, resource string) (map[string]string, error) {
	values := make(map[string]string, len(filters))
	for _, param := range filters {
		if _, seen := values[param.key]; seen && !lastFilterValueWins(param.key, resource) {
			return nil, errors.New(resource + " list parameters accept one value each")
		}
		values[param.key] = param.value
	}
	return values, nil
}

func lastFilterValueWins(key, resource string) bool {
	return key == "metadata" || key == glanceMetadataFilter || (key == "bootable" && resource == "volume") ||
		(key == "volume_id" && resource == "snapshot")
}

func applyVolumeFilters(values map[string]string, version Version) (app.ListFilter, error) {
	var filter app.ListFilter
	if value, ok := values["consumes_quota"]; ok {
		if !version.AtLeast(3, 31) {
			filter.MatchNothing = true
		} else {
			consumes, err := parseUseQuota(value)
			if err != nil {
				return app.ListFilter{}, err
			}
			filter.ConsumesQuota = &consumes
		}
	}
	for _, key := range []string{"created_at", "updated_at"} {
		value, ok := values[key]
		if !ok {
			continue
		}
		comparisons, err := parseTimeComparisons(value)
		if err != nil {
			return app.ListFilter{}, err
		}
		if key == "created_at" {
			filter.CreatedAt = comparisons
		} else {
			filter.UpdatedAt = comparisons
		}
	}
	if value, ok := values["bootable"]; ok {
		if version.AtLeast(3, 2) {
			bootable, valid := parseStrictBool(value)
			if !valid {
				return app.ListFilter{}, errors.New("Invalid input received: 'bootable = " + value + "'")
			}
			filter.Bootable = &bootable
		} else {
			bootable := parseBootableListFilter(value)
			filter.Bootable = &bootable
		}
	}
	if value, ok := values["name"]; ok {
		filter.Name = &value
	}
	if value, ok := values["metadata"]; ok {
		filter.Metadata = parseVolumeMetadataFilter(value)
	}
	if value, ok := values[glanceMetadataFilter]; ok {
		filter.ImageMetadata = parseVolumeMetadataFilter(value)
	}
	if value, ok := values["status"]; ok {
		if literal := evalFilterLiteral(value); literal.kind == literalText {
			status := domain.State(literal.text)
			filter.Status = &status
		} else {
			filter.MatchNothing = true
		}
	}
	for key, target := range map[string]**app.FieldMatch{
		"availability_zone": &filter.AvailabilityZone,
		"migration_status":  &filter.MigrationStatus,
		"group_id":          &filter.GroupID,
	} {
		value, ok := values[key]
		if !ok {
			continue
		}
		switch literal := evalFilterLiteral(value); literal.kind {
		case literalText:
			*target = &app.FieldMatch{Value: literal.text}
		case literalNone:
			*target = &app.FieldMatch{Null: true}
		default:
			filter.MatchNothing = true
		}
	}
	if value, ok := values["size"]; ok {
		if size, whole := evalFilterLiteral(value).wholeNumber(); whole {
			filter.Size = &size
		} else {
			filter.MatchNothing = true
		}
	}
	return filter, nil
}

func applySnapshotFilters(values map[string]string) (app.SnapshotFilter, error) {
	var filter app.SnapshotFilter
	if value, ok := values["name"]; ok {
		filter.Name = &value
	}
	if value, ok := values["status"]; ok {
		status := domain.State(value)
		filter.Status = &status
	}
	if value, ok := values["volume_id"]; ok {
		filter.VolumeID = &value
	}
	if value, ok := values["metadata"]; ok {
		filter.Metadata = parseVolumeMetadataFilter(value)
	}
	if value, ok := values["availability_zone"]; ok && value != "" {
		filter.AvailabilityZone = &value
	}
	if value, ok := values["consumes_quota"]; ok {
		consumes, err := parseUseQuota(value)
		if err != nil {
			return app.SnapshotFilter{}, err
		}
		filter.ConsumesQuota = &consumes
	}
	return filter, nil
}

func applyBackupFilters(values map[string]string) app.BackupFilter {
	var filter app.BackupFilter
	if value, ok := values["name"]; ok {
		filter.Name = &value
	}
	if value, ok := values["status"]; ok {
		status := domain.State(value)
		filter.Status = &status
	}
	if value, ok := values["volume_id"]; ok {
		filter.VolumeID = &value
	}
	return filter
}

var (
	trueStrings  = []string{"1", "t", "true", "on", "y", "yes"}
	falseStrings = []string{"0", "f", "false", "off", "n", "no"}
)

func parseStrictBool(value string) (bool, bool) {
	return parseBoolString(strings.ToLower(strings.TrimSpace(value)))
}

func parseUseQuota(value string) (bool, error) {
	parsed, valid := parseBoolString(strings.ToLower(value))
	if !valid {
		return false, errors.New("Value '" + value + "' for 'use_quota' is not a boolean.")
	}
	return parsed, nil
}

func parseBoolString(lowered string) (bool, bool) {
	switch {
	case slices.Contains(trueStrings, lowered):
		return true, true
	case slices.Contains(falseStrings, lowered):
		return false, true
	default:
		return false, false
	}
}

var timeOperators = []app.TimeOperator{
	app.TimeGreater, app.TimeGreaterOrEqual, app.TimeEqual,
	app.TimeNotEqual, app.TimeLess, app.TimeLessOrEqual,
}

func parseTimeComparisons(value string) (app.TimeFilter, error) {
	filter := app.TimeFilter{}
	for _, unit := range strings.Split(value, ",") {
		operator, stamp, found := strings.Cut(unit, ":")
		if !found {
			stamp = unit
		}
		if !slices.Contains(timeOperators, app.TimeOperator(operator)) {
			return nil, errors.New("Invalid " + operator + " operator")
		}
		parsed, ok := parseISOTime(stamp)
		if !ok {
			return nil, errors.New("Invalid " + stamp + " value")
		}
		comparison := app.TimeComparison{Operator: app.TimeOperator(operator), Time: parsed}
		if index := slices.IndexFunc(filter, func(existing app.TimeComparison) bool {
			return existing.Operator == comparison.Operator
		}); index >= 0 {
			filter[index] = comparison
		} else {
			filter = append(filter, comparison)
		}
	}
	return filter, nil
}
