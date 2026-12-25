package compute

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// refuseUndecodableQuery answers as every Nova query schema does ahead of the
// policy check.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L404-L413
func refuseUndecodableQuery(w http.ResponseWriter, r *http.Request) bool {
	if webob.IsUTF8Query(r.URL.RawQuery) {
		return false
	}
	writeFault(w, http.StatusBadRequest, "badRequest", "Query string is not UTF-8 encoded")
	return true
}

// stdlibQuery reads the query with Python's urllib.parse.parse_qs, which does
// not separate at ';', for the values that Nova takes from it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/simple_tenant_usage.py#L250-L255
func stdlibQuery(r *http.Request) url.Values {
	query := url.Values{}
	for pair := range strings.SplitSeq(r.URL.RawQuery, "&") {
		if name, value, _ := strings.Cut(pair, "="); value != "" {
			query.Add(pythontext.UnquotePlus(name), pythontext.UnquotePlus(value))
		}
	}
	return query
}
