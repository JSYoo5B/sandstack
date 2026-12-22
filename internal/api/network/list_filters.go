package network

import (
	"net/http"
	"slices"
)

// rejectInvalidFilters answers query keys that are not filterable attributes
// with Neutron's filter validation message.
func rejectInvalidFilters(w http.ResponseWriter, rawQuery string, filters ...string) bool {
	invalid := slices.DeleteFunc(orderedQueryKeys(rawQuery), func(key string) bool {
		switch key {
		case "limit", "marker", "page_reverse", "sort_key", "sort_dir", "fields":
			return true
		}
		return slices.Contains(filters, key)
	})
	if len(invalid) == 0 {
		return false
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest", pythonList(invalid)+" is invalid attribute for filtering")
	return true
}
