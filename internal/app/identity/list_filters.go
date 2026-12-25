package identity

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	comparatorEquals = "equals"
	maxColumnLength  = 64
)

type ListFilters struct {
	Filters []ListFilter
	Policy  map[string]string
}

func NewListFilters(query map[string][]string, supported ...string) ListFilters {
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return NewOrderedListFilters(keys, query, supported...)
}

// NewOrderedListFilters reads the keys in the given order. Keystone applies
// filters in request order, so an earlier one decides whether a later one has a
// value left to compare.
//
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L838-L854
func NewOrderedListFilters(keys []string, query map[string][]string, supported ...string) ListFilters {
	filters := ListFilters{Policy: map[string]string{}}
	for _, key := range keys {
		values := query[key]
		if len(values) == 0 {
			continue
		}
		if contains(supported, key) {
			filters.Policy[key] = values[0]
			for _, value := range values {
				filters.Filters = append(filters.Filters, ListFilter{
					Name: key, Value: value, Comparator: comparatorEquals, CaseSensitive: true,
				})
			}
			continue
		}
		for _, name := range supported {
			if !strings.HasPrefix(key, name+"__") {
				continue
			}
			_, comparator, _ := strings.Cut(key, "__")
			caseSensitive := true
			if strings.HasPrefix(comparator, "i") {
				caseSensitive = false
				comparator = comparator[1:]
			}
			for _, value := range values {
				filters.Filters = append(filters.Filters, ListFilter{
					Name: name, Value: value, Comparator: comparator, CaseSensitive: caseSensitive,
				})
			}
		}
	}
	return filters
}

func InexactListFilters(query map[string][]string, supported ...string) []ListFilter {
	inexact := map[string][]string{}
	for key, values := range query {
		if strings.Contains(key, "__") {
			inexact[key] = values
		}
	}
	return NewListFilters(inexact, supported...).Filters
}

func matchStoredFilters(filters []ListFilter, attributes map[string]any, lengths map[string]int) bool {
	for _, filter := range filters {
		if !filter.storageSatisfies() {
			continue
		}
		if matched, possible := filter.matchStorage(attributes, lengths); !matched || !possible {
			return false
		}
	}
	return true
}

// A driver leaves limiting to the controller while a filter is unsatisfied.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L530-L564
func hasDeferredFilters(filters []ListFilter) bool {
	return slices.ContainsFunc(filters, func(filter ListFilter) bool { return !filter.storageSatisfies() })
}

func matchDeferredFilters(filters []ListFilter, attributes map[string]any) bool {
	for _, filter := range filters {
		if !filter.storageSatisfies() && !filter.matchAttribute(attributes) {
			return false
		}
	}
	return true
}

// The controller applies the filters that the driver left, one after another. A
// comparison with a value that is not text fails, as Python's does.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L783-L854
func filterByController[T any](
	records []T, filters []ListFilter, attributes func(T) map[string]any,
) ([]T, error) {
	for _, filter := range filters {
		kept := make([]T, 0, len(records))
		for _, record := range records {
			value, present := attributes(record)[filter.Name]
			matched, err := matchControllerValue(filter, value, present)
			if err != nil {
				return nil, err
			}
			if matched {
				kept = append(kept, record)
			}
		}
		records = kept
	}
	return records, nil
}

func deferredFilters(filters []ListFilter) []ListFilter {
	var deferred []ListFilter
	for _, filter := range filters {
		if !filter.storageSatisfies() {
			deferred = append(deferred, filter)
		}
	}
	return deferred
}

var (
	directoryColumnLengths            = map[string]int{"name": maxColumnLength, "domain_id": maxColumnLength}
	applicationCredentialColumnLength = map[string]int{"name": 255}
	accessRuleColumnLengths           = map[string]int{"service": 64, "path": 128, "method": 16}
	credentialColumnLengths           = map[string]int{"user_id": maxColumnLength, "type": 255}
)

func (f ListFilters) has(name string) bool {
	for _, filter := range f.Filters {
		if filter.Name == name && filter.Comparator == comparatorEquals {
			return true
		}
	}
	return false
}

func (f ListFilters) with(filter ListFilter) ListFilters {
	f.Filters = append(append([]ListFilter{}, f.Filters...), filter)
	return f
}

func (f ListFilters) matchAttributes(attributes map[string]any) bool {
	for _, filter := range f.Filters {
		if !filter.matchAttribute(attributes) {
			return false
		}
	}
	return true
}

func (f ListFilter) matchAttribute(attributes map[string]any) bool {
	value, present := attributes[f.Name]
	if f.Comparator == comparatorEquals {
		if flag, isBool := value.(bool); isBool {
			return flag == !falseString(f.Value)
		}
		text, isText := value.(string)
		return isText && text == f.Value
	}
	if !present {
		return false
	}
	text, isText := value.(string)
	if !isText {
		return !knownComparator(f.Comparator)
	}
	want := f.Value
	if !f.CaseSensitive {
		want, text = strings.ToLower(want), strings.ToLower(text)
	}
	switch f.Comparator {
	case "contains":
		return strings.Contains(text, want)
	case "startswith":
		return strings.HasPrefix(text, want)
	case "endswith":
		return strings.HasSuffix(text, want)
	}
	return true
}

func (f ListFilter) storageSatisfies() bool {
	return f.Comparator == comparatorEquals || (!f.CaseSensitive && knownComparator(f.Comparator))
}

func (f ListFilter) matchStorage(attributes map[string]any, lengths map[string]int) (matched, possible bool) {
	value := attributes[f.Name]
	limit, bounded := lengths[f.Name]
	if f.Comparator == comparatorEquals {
		if flag, isBool := value.(bool); isBool {
			return flag == !falseString(f.Value), true
		}
		if bounded && utf8.RuneCountInString(f.Value) > limit {
			return false, false
		}
		text, isText := value.(string)
		return isText && text == f.Value, true
	}
	if bounded && utf8.RuneCountInString(f.Value) > limit {
		return false, false
	}
	text, isText := value.(string)
	if !isText {
		return false, true
	}
	pattern := f.Value
	switch f.Comparator {
	case "contains":
		pattern = "%" + pattern + "%"
	case "startswith":
		pattern += "%"
	case "endswith":
		pattern = "%" + pattern
	}
	return regexp.MustCompile("(?is)^" + likePattern(pattern) + "$").MatchString(text), true
}

func knownComparator(comparator string) bool {
	return comparator == "contains" || comparator == "startswith" || comparator == "endswith"
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
