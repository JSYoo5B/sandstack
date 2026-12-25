package compute

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L21-L27
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L117-L139
var (
	flavorListParameters = []string{"limit", "marker", "is_public", "minRam", "minDisk", "sort_key", "sort_dir"}

	flavorSortKeys = []string{
		"created_at", "description", "disabled", "ephemeral_gb", "flavorid", "id", "is_public", "memory_mb",
		"name", "root_gb", "rxtx_factor", "swap", "updated_at", "vcpu_weight", "vcpus",
	}
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L139-L145
func flavorListVocabulary(version microversion) (parameters, sortKeys []string) {
	if !version.atLeast(flavorCleanupVersion) {
		return flavorListParameters, flavorSortKeys
	}
	return append(slices.Clone(flavorListParameters), "name"), slices.DeleteFunc(slices.Clone(flavorSortKeys),
		func(key string) bool { return key == "rxtx_factor" })
}

func flavorListQuery(version microversion) schema {
	parameters, sortKeys := flavorListVocabulary(version)
	choices := func(names ...string) schemaRule {
		values := make([]pyValue, len(names))
		for i, name := range names {
			values[i] = pyValue{kind: pyString, text: name}
		}
		return enumRule(values...)
	}
	rules := schema{propertiesRule(
		property{"limit", multiParam(nonNegativeIntegerParameter)},
		property{"marker", multiParam(stringParameter)},
		property{"is_public", multiParam(stringParameter)},
		property{"minRam", multiParam(stringParameter)},
		property{"minDisk", multiParam(stringParameter)},
		property{"sort_key", multiParam(schema{typeRule("string"), choices(sortKeys...)})},
		property{"sort_dir", multiParam(schema{typeRule("string"), choices("asc", "desc")})},
	)}
	if version.atLeast(flavorCleanupVersion) {
		rules = append(rules, propertiesRule(property{"name", multiParam(stringParameter)}))
	}
	if version.atLeast(apiCleanupVersion) {
		rules = append(rules, closedRule(parameters...))
	}
	return rules
}

func (h handler) listFlavorsDetailed(w http.ResponseWriter, r *http.Request, scope requestScope) {
	results, links, ok := h.pagedFlavors(w, r, scope, "/flavors/detail")
	if !ok {
		return
	}
	extraSpecs := h.flavorExtraSpecsVisible(scope)
	flavors := make([]any, len(results))
	for index, flavor := range results {
		flavors[index] = h.describeFlavor(r, flavor, scope, extraSpecs)
	}
	writeFlavorList(w, flavors, links)
}

func (h handler) listFlavorsBasic(w http.ResponseWriter, r *http.Request, scope requestScope) {
	results, links, ok := h.pagedFlavors(w, r, scope, "/flavors")
	if !ok {
		return
	}
	flavors := make([]any, len(results))
	for index, flavor := range results {
		summary := flavorSummary{
			ID: flavor.ID, Name: flavor.Name,
			Links: h.flavorLinks(r, flavor.ID, scope.pathProject),
		}
		flavors[index] = summary
		if scope.version.atLeast(55) {
			flavors[index] = flavorSummaryV255{flavorSummary: summary, Description: flavor.Description}
		}
	}
	writeFlavorList(w, flavors, links)
}

func writeFlavorList(w http.ResponseWriter, flavors []any, links []resourceLink) {
	writeJSON(w, http.StatusOK, struct {
		Flavors []any          `json:"flavors"`
		Links   []resourceLink `json:"flavors_links,omitempty"`
	}{Flavors: flavors, Links: links})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L212-L262
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L388-L445
func (h handler) pagedFlavors(
	w http.ResponseWriter, r *http.Request, scope requestScope, collection string,
) ([]domaincompute.Flavor, []resourceLink, bool) {
	refuse := func(message string) ([]domaincompute.Flavor, []resourceLink, bool) {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return nil, nil, false
	}
	if _, err := webob.ParseQuery(r.URL.RawQuery); err != nil {
		return refuse("The flavor list query is malformed.")
	}
	if fault := checkQuerySchema(r, flavorListQuery(scope.version)); fault != "" {
		return refuse(fault)
	}
	query := webob.Query(r.URL.RawQuery)
	known := url.Values{}
	parameters, _ := flavorListVocabulary(scope.version)
	for _, name := range parameters {
		if values := query[name]; len(values) > 0 {
			known.Set(name, values[len(values)-1])
		}
	}

	page := appcompute.FlavorPage{
		SortKey:    known.Get("sort_key"),
		Descending: known.Get("sort_dir") == "desc",
		Limit:      maxServerListLimit,
	}
	if known.Has("limit") {
		page.Limit, _ = parseServerListLimit(known.Get("limit"))
	}
	if known.Has("marker") {
		marker := known.Get("marker")
		page.Marker = &marker
	}

	public := true
	filter := appcompute.FlavorFilter{Public: &public, EnabledOnly: !scope.admin}
	if known.Has("is_public") && scope.admin && !parseFlavorPublicFilter(w, known.Get("is_public"), &filter) {
		return nil, nil, false
	}
	for _, minimum := range []struct {
		parameter string
		target    *int
	}{{"minRam", &filter.MinRAM}, {"minDisk", &filter.MinDisk}} {
		if !known.Has(minimum.parameter) {
			continue
		}
		value, valid := parseFlavorMinimum(known.Get(minimum.parameter))
		if !valid {
			return refuse("Invalid " + minimum.parameter + " filter [" + known.Get(minimum.parameter) + "]")
		}
		*minimum.target = value
	}
	if known.Has("name") {
		filter.Name = flavorNamePattern(known.Get("name"))
	}

	flavors, err := h.service.ListFlavorPage(scope.flavorAccess(), filter, page)
	if errors.Is(err, appcompute.ErrFlavorMarkerNotFound) {
		return refuse("marker [" + *page.Marker + "] not found")
	}
	var links []resourceLink
	if page.Limit > 0 && len(flavors) == page.Limit {
		known.Set("marker", flavors[len(flavors)-1].ID)
		href := h.endpointURL(r, Path+computeProjectPath(scope.pathProject)+collection) + "?" + known.Encode()
		links = []resourceLink{{Rel: "next", Href: href}}
	}
	return flavors, links, true
}

func flavorNamePattern(value string) *regexp.Regexp {
	pattern, err := compileListPattern(value)
	if err != nil {
		return matchNothing
	}
	return pattern
}

func parseFlavorMinimum(text string) (int, bool) {
	canonical, valid := integers.Parse(text)
	if !valid {
		return 0, false
	}
	value, err := strconv.Atoi(canonical)
	switch {
	case err == nil:
		return value, true
	case strings.HasPrefix(canonical, "-"):
		return math.MinInt, true
	}
	return math.MaxInt, true
}

func parseFlavorPublicFilter(w http.ResponseWriter, value string, filter *appcompute.FlavorFilter) bool {
	if pythontext.Lower(value) == "none" {
		filter.Public = nil
		return true
	}
	public, known := strictBoolean(value)
	if !known {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid is_public filter ["+value+"]")
		return false
	}
	filter.Public = &public
	return true
}
