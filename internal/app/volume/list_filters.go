package volume

import (
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// FieldMatch selects an exact value, or an unset field when Null is true.
type FieldMatch struct {
	Value string
	Null  bool
}

func (m *FieldMatch) matches(value string, set bool) bool {
	if m == nil {
		return true
	}
	if m.Null {
		return !set
	}
	return set && value == m.Value
}

type TimeOperator string

const (
	TimeGreater        TimeOperator = "gt"
	TimeGreaterOrEqual TimeOperator = "gte"
	TimeEqual          TimeOperator = "eq"
	TimeNotEqual       TimeOperator = "neq"
	TimeLess           TimeOperator = "lt"
	TimeLessOrEqual    TimeOperator = "lte"
)

type TimeComparison struct {
	Operator TimeOperator
	Time     time.Time
}

// TimeFilter matches a set timestamp satisfying any of its comparisons at
// microsecond precision. A nil filter matches everything.
type TimeFilter []TimeComparison

func (f TimeFilter) matches(value time.Time) bool {
	if f == nil {
		return true
	}
	if value.IsZero() {
		return false
	}
	value = value.UTC().Truncate(time.Microsecond)
	for _, comparison := range f {
		order := value.Compare(comparison.Time.UTC().Truncate(time.Microsecond))
		switch comparison.Operator {
		case TimeGreater:
			if order > 0 {
				return true
			}
		case TimeGreaterOrEqual:
			if order >= 0 {
				return true
			}
		case TimeEqual:
			if order == 0 {
				return true
			}
		case TimeNotEqual:
			if order != 0 {
				return true
			}
		case TimeLess:
			if order < 0 {
				return true
			}
		case TimeLessOrEqual:
			if order <= 0 {
				return true
			}
		}
	}
	return false
}

func (f ListFilter) matchesVolume(volume domain.Volume) bool {
	return !f.MatchNothing &&
		(f.ProjectID == nil || volume.ProjectID == *f.ProjectID) &&
		f.matches(volume.Name, volume.State) &&
		(f.Bootable == nil || volume.Bootable == *f.Bootable) &&
		f.matchesMetadata(volume) &&
		matchesUserMetadata(f.ImageMetadata, volume.ImageMetadata) &&
		f.AvailabilityZone.matches(StandardAvailabilityZone, true) &&
		f.MigrationStatus.matches("", false) &&
		f.GroupID.matches("", false) &&
		(f.Size == nil || volume.Size == *f.Size) &&
		f.CreatedAt.matches(volume.CreatedAt) &&
		f.UpdatedAt.matches(volume.UpdatedAt) &&
		(f.ConsumesQuota == nil || *f.ConsumesQuota)
}

func matchesUserMetadata(filter, metadata map[string]string) bool {
	if filter == nil {
		return true
	}
	if len(filter) == 0 {
		return false
	}
	for key, value := range filter {
		if stored, ok := metadata[key]; !ok || stored != value {
			return false
		}
	}
	return true
}

type listedItem struct {
	name      domain.NullableText
	createdAt time.Time
	id        string
}

func compareListed(a, b listedItem, order SortOrder) int {
	switch order {
	case SortCreatedAtAscending:
		return compareCreated(a, b)
	case SortCreatedAtDescending:
		return -compareCreated(a, b)
	case SortNameAscending:
		if nameOrder := compareNames(a.name, b.name); nameOrder != 0 {
			return nameOrder
		}
		return compareCreated(a, b)
	case SortNameDescending:
		if nameOrder := compareNames(a.name, b.name); nameOrder != 0 {
			return -nameOrder
		}
		return -compareCreated(a, b)
	default:
		return strings.Compare(a.id, b.id)
	}
}

func compareCreated(a, b listedItem) int {
	if createdOrder := a.createdAt.Compare(b.createdAt); createdOrder != 0 {
		return createdOrder
	}
	return strings.Compare(a.id, b.id)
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
