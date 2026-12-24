package compute

import (
	"net/http"
	"net/url"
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

// nextLinkQuery repeats a list query in its next link. Nova drops parameters
// outside its schema and keeps the greatest value of a repeated one.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L388-L396
func nextLinkQuery(given url.Values, marker string, names ...string) url.Values {
	query := url.Values{}
	for _, name := range names {
		if values := given[name]; len(values) > 0 {
			query.Set(name, slices.Max(values))
		}
	}
	query.Set("marker", marker)
	return query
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
