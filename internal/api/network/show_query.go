package network

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// showQuery holds what Neutron validates on a show of a resource it serves
// through pecan, although only fields changes the response.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L76-L99
type showQuery struct {
	filters, sortKeys []string
	convert           func(url.Values) error
}

var (
	networkShowQuery = showQuery{filters: networkFilters, sortKeys: networkSortKeys, convert: convertNetworkFilters}
	subnetShowQuery  = showQuery{filters: subnetFilters, sortKeys: subnetSortKeys, convert: convertSubnetFilters}
	portShowQuery    = showQuery{filters: portFilters, sortKeys: portSortKeys, convert: convertPortFilters}
)

// withShowQuery refuses a query in the order of Neutron's hook: filters,
// pagination, then sorting. It runs before the resource is looked up.
func withShowQuery(accepted showQuery, next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		// A pair Go cannot decode is still checked by its key.
		query, _ := url.ParseQuery(r.URL.RawQuery)
		if rejectInvalidFilters(w, r.URL.RawQuery, accepted.filters...) {
			return
		}
		if err := accepted.convert(nonEmptyValues(query)); err != nil {
			if !writeRequestError(w, err) {
				writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			}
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

func nonEmptyValues(query url.Values) url.Values {
	kept := url.Values{}
	for key, values := range query {
		for _, value := range values {
			if value != "" {
				kept.Add(key, value)
			}
		}
	}
	return kept
}

func convertBooleanFilters(query url.Values, keys ...string) error {
	for _, key := range keys {
		if _, err := parseNativeBooleanFilters(query[key]); err != nil {
			return err
		}
	}
	return nil
}

func convertNetworkFilters(query url.Values) error {
	if err := convertBooleanFilters(query, "shared", "admin_state_up", "router:external", "is_default"); err != nil {
		return err
	}
	if _, err := parseProviderFilter(query); err != nil {
		return err
	}
	_, err := parseIntegerFilter(query["mtu"])
	return err
}

func convertSubnetFilters(query url.Values) error {
	for _, value := range query["ip_version"] {
		if _, ok := integers.Parse(value); !ok {
			return subnetIPVersionFilterError{value: value}
		}
	}
	return convertBooleanFilters(query, "enable_dhcp", "shared")
}

func convertPortFilters(query url.Values) error {
	if err := convertBooleanFilters(query, "admin_state_up"); err != nil {
		return err
	}
	entries := query["fixed_ips"]
	if len(entries) == 1 && entries[0] == "True" {
		return nil
	}
	for _, entry := range entries {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || pythontext.TrimSpace(key) == "" {
			return fmt.Errorf("Invalid input for operation: '%s' is not of the form <key>=[value].", entry)
		}
	}
	return nil
}
