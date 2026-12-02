package image

import (
	"errors"
	"regexp"
	"strings"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

var imageDatePattern = regexp.MustCompile(
	`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`,
)

var errImageCreatedAtDate = errors.New(`Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`)
var errImageUpdatedAtDate = errors.New(`Bad "updated_at" query filter format. Use ISO 8601 DateTime notation.`)
var errImageDateOperator = errors.New("Unable to filter on a unknown operator.")

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L541-L554
func parseImageDateFilter(field, value string) (*app.DateFilter, error) {
	operator, operand := "eq", value
	if _, ok := parseImageDate(value); !ok {
		if prefix, remainder, found := strings.Cut(value, ":"); found {
			operator, operand = prefix, remainder
		}
	}
	checkpoint, ok := parseImageDate(operand)
	if !ok {
		if field == "created_at" {
			return nil, errImageCreatedAtDate
		}
		return nil, errImageUpdatedAtDate
	}
	comparisons := map[string]app.DateComparison{
		"eq": app.DateEqual, "neq": app.DateNotEqual,
		"gt": app.DateGreaterThan, "gte": app.DateGreaterThanOrEqual,
		"lt": app.DateLessThan, "lte": app.DateLessThanOrEqual,
	}
	comparison, ok := comparisons[operator]
	if !ok {
		return nil, errImageDateOperator
	}
	return &app.DateFilter{Comparison: comparison, Value: checkpoint}, nil
}

func parseImageDate(value string) (time.Time, bool) {
	if !imageDatePattern.MatchString(value) {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.Year() < 1 {
		return time.Time{}, false
	}
	parsed = parsed.UTC().Truncate(time.Microsecond)
	return parsed, parsed.Year() >= 1 && parsed.Year() <= 9999
}
