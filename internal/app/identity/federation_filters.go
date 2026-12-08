package identity

import (
	"slices"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Exact Boolean values are converted using attr_as_boolean; inexact Boolean
// operations left by SQL reach the controller's Python string operations.
func federationListFilters(filters ListFilters, columns catalogColumns) (ListFilters, ListFilters) {
	sqlFilters := ListFilters{Policy: filters.Policy}
	controllerFilters := ListFilters{}
	for _, filter := range filters.Filters {
		if filter.Name == "enabled" && filter.Comparator == comparatorEquals {
			filter.Value = pythontext.TrimSpace(filter.Value)
		}
		if slices.Contains(columns.names, filter.Name) && filter.storageSatisfies() {
			sqlFilters.Filters = append(sqlFilters.Filters, filter)
		} else {
			controllerFilters.Filters = append(controllerFilters.Filters, filter)
		}
	}
	return sqlFilters, controllerFilters
}

func filterFederationRecords[T any](
	records []T, filters ListFilters, columns catalogColumns, attributes func(T) map[string]any,
) ([]T, error) {
	sqlFilters, controllerFilters := federationListFilters(filters, columns)
	records = filterRecords(records, sqlFilters, columns, attributes)
	for _, filter := range controllerFilters.Filters {
		if len(records) != 0 && filter.Name == "enabled" {
			if filter.CaseSensitive && filter.Comparator == "contains" {
				return nil, ValidationError{Message: "argument of type 'bool' is not iterable"}
			}
			if !filter.CaseSensitive || knownComparator(filter.Comparator) {
				return nil, ErrUnexpected
			}
		}
		records = filterRecords(records, ListFilters{Filters: []ListFilter{filter}}, catalogColumns{}, attributes)
	}
	return records, nil
}
