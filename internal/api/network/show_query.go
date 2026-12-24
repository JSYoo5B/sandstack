package network

import (
	"net/http"
	"net/url"
)

// showQuery holds what Neutron validates on a show of a resource it serves
// through pecan, although only fields changes the response.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L76-L99
type showQuery struct {
	filters, sortKeys []string
	converters        filterConverters
}

var (
	networkShowQuery = showQuery{filters: networkFilters, sortKeys: networkSortKeys, converters: networkFilterConverters}
	subnetShowQuery  = showQuery{filters: subnetFilters, sortKeys: subnetSortKeys, converters: subnetFilterConverters}
	portShowQuery    = showQuery{filters: portFilters, sortKeys: portSortKeys, converters: portFilterConverters}
)

// withShowQuery refuses a query in the order of Neutron's hook: filters,
// pagination, then sorting. It runs before the resource is looked up.
func withShowQuery(accepted showQuery, next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		// A pair Go cannot decode is still checked by its key.
		query, _ := url.ParseQuery(r.URL.RawQuery)
		if rejectFilters(w, r.URL.RawQuery, accepted.converters, accepted.filters...) {
			return
		}
		if _, err := parsePageOptions(query); err != nil {
			writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		if _, err := parseSort(query, accepted.sortKeys...); err != nil {
			writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
			return
		}
		next(w, r, projectID)
	}
}
