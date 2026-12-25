package dns

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// ListQuery selects one page of a collection. Filters are matched as
// Designate's storage does, after * became %.
type ListQuery struct {
	Marker  *string
	Limit   int64
	SortKey string
	SortDir string
	Filters map[string]string
}

type Page[T any] struct {
	Items []T
	// Total counts the matching items over all pages.
	Total int
}

// column reads the value a query compares: nil, string, int64, or time.Time.
type column[T any] func(item T, name string) any

// paginate sorts the visible items and cuts the page after the marker. The
// marker may be any stored item, whether or not the query matches it.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py
func paginate[T any](stored map[string]*T, visible []*T, query ListQuery, read column[*T]) ([]*T, error) {
	for _, filter := range query.Filters {
		if _, _, err := rangeOf(filter); err != nil {
			return nil, err
		}
	}
	key := cmp.Or(query.SortKey, "created_at")
	if key == "records" {
		return nil, &Error{Kind: KindInvalidSortKey, Message: "Sort key supplied is invalid: records"}
	}
	order := func(a, b *T) int {
		result := cmp.Or(compareColumns(read(a, key), read(b, key)), compareColumns(read(a, "id"), read(b, "id")))
		if query.SortDir == "desc" {
			return -result
		}
		return result
	}
	if query.Marker != nil {
		if !uuids.IsLike(*query.Marker) {
			return nil, &Error{Kind: KindInvalidMarker}
		}
		marker, ok := stored[canonicalID(*query.Marker)]
		if !ok {
			// Designate has already overwritten the marker it formats here.
			return nil, &Error{Kind: KindMarkerNotFound, Message: "Marker None could not be found"}
		}
		visible = slices.DeleteFunc(visible, func(item *T) bool { return order(item, marker) <= 0 })
	}
	slices.SortFunc(visible, order)
	if int64(len(visible)) > query.Limit {
		visible = visible[:query.Limit]
	}
	return visible, nil
}

func compareColumns(a, b any) int {
	switch a := a.(type) {
	case nil:
		if b == nil {
			return 0
		}
		return -1
	case string:
		if b, ok := b.(string); ok {
			return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	case int64:
		if b, ok := b.(int64); ok {
			return cmp.Compare(a, b)
		}
	case time.Time:
		if b, ok := b.(time.Time); ok {
			return a.Compare(b)
		}
	}
	return 1
}

func matchesAll[T any](item T, filters map[string]string, read column[T]) bool {
	for name, filter := range filters {
		if !matches(read(item, name), filter) {
			return false
		}
	}
	return true
}

// matches applies one criterion. A leading operator or a wildcard changes the
// comparison, and NULL matches nothing.
func matches(value any, filter string) bool {
	if value == nil {
		return false
	}
	if strings.Contains(filter, "%") {
		return like(columnText(value), filter)
	}
	for _, operator := range []struct {
		prefix string
		holds  func(int) bool
	}{
		{"!", func(order int) bool { return order != 0 }},
		{"<=", func(order int) bool { return order <= 0 }},
		{"<", func(order int) bool { return order < 0 }},
		{">=", func(order int) bool { return order >= 0 }},
		{">", func(order int) bool { return order > 0 }},
	} {
		if operand, ok := strings.CutPrefix(filter, operator.prefix); ok {
			return operator.holds(compareOperand(value, operand))
		}
	}
	if isRange(filter) {
		low, high, err := rangeOf(filter)
		return err == nil && compareOperand(value, low) >= 0 && compareOperand(value, high) <= 0
	}
	return compareOperand(value, filter) == 0
}

// isRange reports a filter that no earlier rule of matches takes.
func isRange(filter string) bool {
	return strings.HasPrefix(filter, "BETWEEN") && !strings.Contains(filter, "%")
}

// rangeOf reads "BETWEEN low,high". Designate fails in Python when the space or
// the comma is missing, and ignores further values.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L150-L155
func rangeOf(filter string) (low, high string, err error) {
	if !isRange(filter) {
		return "", "", nil
	}
	_, bounds, _ := strings.Cut(filter, " ")
	values := strings.Split(bounds, ",")
	if len(values) < 2 {
		return "", "", &Error{Kind: KindUnknown}
	}
	return strings.Trim(values[0], " "), strings.Trim(values[1], " "), nil
}

func compareOperand(value any, operand string) int {
	if number, ok := value.(int64); ok {
		parsed, _ := strconv.ParseInt(strings.TrimFunc(operand, pythontext.IsSpace), 10, 64)
		return cmp.Compare(number, parsed)
	}
	return compareColumns(value, operand)
}

func columnText(value any) string {
	if number, ok := value.(int64); ok {
		return strconv.FormatInt(number, 10)
	}
	text, _ := value.(string)
	return text
}

func optionalText(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}
