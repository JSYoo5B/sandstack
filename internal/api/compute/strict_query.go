package compute

import (
	"net/http"
	"slices"
	"strings"
)

const apiCleanupVersion = 75

func unexpectedQueryFault(rawQuery string, allowed []string) string {
	var unexpected []string
	for _, key := range orderedQueryKeys(rawQuery) {
		if !slices.Contains(allowed, key) {
			unexpected = append(unexpected, pythonRepr(key))
		}
	}
	switch len(unexpected) {
	case 0:
		return ""
	case 1:
		return "Additional properties are not allowed (" + unexpected[0] + " was unexpected)"
	default:
		return "Additional properties are not allowed (" + strings.Join(unexpected, ", ") + " were unexpected)"
	}
}

func strictQuery(
	next func(http.ResponseWriter, *http.Request, requestScope), allowed ...string,
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if scope.version.atLeast(apiCleanupVersion) {
			if fault := unexpectedQueryFault(r.URL.RawQuery, allowed); fault != "" {
				writeFault(w, http.StatusBadRequest, "badRequest", fault)
				return
			}
		}
		next(w, r, scope)
	}
}
