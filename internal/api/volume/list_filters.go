package volume

import (
	"errors"
	"slices"
	"strings"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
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

func legacyListFilters(resource string) []string {
	var allowed []string
	switch resource {
	case "volume":
		allowed = slices.Clone(enabledResourceFilters("volume"))
	case "snapshot":
		allowed = []string{"status", "volume_id", "name", "metadata"}
	case "backup":
		allowed = []string{"name", "status", "volume_id"}
	}
	return allowed
}

func selectListFilters(filters []queryParam, resource string, version Version) ([]queryParam, error) {
	if version.AtLeast(3, 31) {
		return rejectInvalidFilters(filters, resource)
	}
	return removeUnknownFilters(filters, legacyListFilters(resource))
}

var errRepeatedUnknownFilter = errors.New("unknown filter repeated")

func removeUnknownFilters(filters []queryParam, allowed []string) ([]queryParam, error) {
	var kept []queryParam
	removed := map[string]bool{}
	for _, param := range filters {
		switch {
		case slices.Contains(allowed, param.key):
			kept = append(kept, param)
		case removed[param.key]:
			return nil, errRepeatedUnknownFilter
		default:
			removed[param.key] = true
		}
	}
	return kept, nil
}

var unevaluatedVolumeFilters = []string{
	"name", "display_name", "bootable", "created_at", "updated_at", "use_quota", "consumes_quota",
}

func withoutShadowedLiterals(filters []queryParam) []queryParam {
	evaluated := map[string]bool{}
	var kept []queryParam
	for _, param := range filters {
		if !slices.Contains(unevaluatedVolumeFilters, param.key) {
			literal := evalFilterLiteral(param.value)
			if literal.kind != literalText || literal.text != param.value {
				evaluated[param.key] = true
			} else if evaluated[param.key] {
				continue
			}
		}
		kept = append(kept, param)
	}
	return kept
}

func effectiveFilterValues(filters []queryParam, resource string, version Version) (map[string]string, bool) {
	values := make(map[string]string, len(filters))
	matchNothing, invalidBootable := false, false
	for _, param := range filters {
		if _, seen := values[param.key]; seen && (param.key == "name" || param.key == "consumes_quota") {
			matchNothing = true
		}
		if param.key == "bootable" && resource == "volume" && version.AtLeast(3, 2) {
			if invalidBootable {
				continue
			}
			_, valid := parseStrictBool(param.value)
			invalidBootable = !valid
		}
		values[param.key] = param.value
	}
	return values, matchNothing
}

func applyVolumeFilters(values map[string]string, version Version) (app.ListFilter, error) {
	var filter app.ListFilter
	if value, ok := values["consumes_quota"]; ok {
		if !version.AtLeast(3, 31) {
			filter.MatchNothing, filter.Invalid = true, true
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
	if invalidDictionary(values, "metadata") || invalidDictionary(values, glanceMetadataFilter) {
		filter.Invalid = true
	}
	if value, ok := values["status"]; ok {
		switch literal := evalFilterLiteral(value); literal.kind {
		case literalText:
			status := domain.State(literal.text)
			filter.Status = &status
		case literalSequence:
			filter.Statuses = []domain.State{}
			for _, text := range literal.texts() {
				filter.Statuses = append(filter.Statuses, domain.State(text))
			}
		default:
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
		case literalSequence:
			*target = &app.FieldMatch{Any: literal.texts()}
		case literalNone:
			*target = &app.FieldMatch{Null: true}
		default:
			filter.MatchNothing = true
		}
	}
	if value, ok := values["size"]; ok {
		literal := evalFilterLiteral(value)
		if size, whole := literal.wholeNumber(); whole {
			filter.Size = &size
		} else if literal.kind == literalSequence {
			filter.Sizes = []int{}
			for _, item := range literal.items {
				if size, whole := item.wholeNumber(); whole {
					filter.Sizes = append(filter.Sizes, size)
				}
			}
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

// parseFilterTime reads a time as oslo's parse_isotime does. Cinder never
// normalizes it, so a time whose UTC form leaves the supported years is valid
// there and stands for the edge year that it names.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L124-L152
func parseFilterTime(stamp string) (time.Time, error) {
	parsed, err := isotime.Parse(stamp)
	if errors.Is(err, isotime.ErrUTCOverflow) {
		return isotime.Parse(stamp[:len("9999")])
	}
	return parsed, err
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
		parsed, err := parseFilterTime(stamp)
		if err != nil {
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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2999-L3016
func invalidDictionary(values map[string]string, key string) bool {
	value, ok := values[key]
	value = strings.TrimSpace(value)
	return ok && !(strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}"))
}
