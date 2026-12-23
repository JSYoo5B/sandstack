package compute

import (
	"net/http"
	"slices"
	"strings"
)

const (
	apiCleanupVersion   = 75
	unknownQueryVersion = 102
)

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
	return strictQueryFrom(apiCleanupVersion, next, allowed...)
}

// closedQuery refuses every query parameter on the routes Nova leaves open
// until it closes their query schemas.
func closedQuery(
	next func(http.ResponseWriter, *http.Request, requestScope),
) func(http.ResponseWriter, *http.Request, requestScope) {
	return strictQueryFrom(unknownQueryVersion, next)
}

func strictQueryFrom(
	minimum int, next func(http.ResponseWriter, *http.Request, requestScope), allowed ...string,
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if scope.version.atLeast(minimum) {
			if fault := unexpectedQueryFault(r.URL.RawQuery, allowed); fault != "" {
				writeFault(w, http.StatusBadRequest, "badRequest", fault)
				return
			}
		}
		next(w, r, scope)
	}
}
