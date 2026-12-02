package image

import "time"

type DateComparison uint8

const (
	DateEqual DateComparison = iota
	DateNotEqual
	DateGreaterThan
	DateGreaterThanOrEqual
	DateLessThan
	DateLessThanOrEqual
)

type DateFilter struct {
	Comparison DateComparison
	Value      time.Time
}

func (f DateFilter) matches(value time.Time) bool {
	if value.IsZero() {
		return false
	}
	value = value.UTC().Truncate(time.Microsecond)
	threshold := f.Value.UTC().Truncate(time.Microsecond)
	switch f.Comparison {
	case DateEqual:
		return value.Equal(threshold)
	case DateNotEqual:
		return !value.Equal(threshold)
	case DateGreaterThan:
		return value.After(threshold)
	case DateGreaterThanOrEqual:
		return !value.Before(threshold)
	case DateLessThan:
		return value.Before(threshold)
	case DateLessThanOrEqual:
		return !value.After(threshold)
	default:
		return false
	}
}
