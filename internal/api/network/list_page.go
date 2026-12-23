package network

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

func parsePageOptions(query url.Values) (app.PageOptions, error) {
	last := func(key string) string {
		if values := query[key]; len(values) > 0 {
			return values[len(values)-1]
		}
		return ""
	}
	var limit int
	if query.Has("limit") {
		var err error
		if limit, err = parseLimit(last("limit")); err != nil {
			return app.PageOptions{}, err
		}
	}
	return app.PageOptions{
		Marker:  last("marker"),
		Limit:   limit,
		Reverse: strings.EqualFold(last("page_reverse"), "true"),
	}, nil
}

// parseLimit converts as Python's int does and names a negative limit by its
// converted value.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L220-L229
func parseLimit(value string) (int, error) {
	converted, ok := integers.Parse(value)
	if ok {
		value = converted
	}
	if !ok || strings.HasPrefix(converted, "-") {
		return 0, fmt.Errorf("Bad limit request: Limit must be an integer 0 or greater and not '%s'.", value)
	}
	limit, err := strconv.Atoi(converted)
	if err != nil {
		return math.MaxInt, nil
	}
	return limit, nil
}

type pageLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

func (h handler) pageLinks(r *http.Request, path string, page app.PageLinks) []pageLink {
	var links []pageLink
	endpoint := h.endpointURL(r, path) + requestedSuffix(r)
	if page.Next {
		query := pageQuery(r.URL.RawQuery, "marker", "page_reverse")
		if page.NextMarker != "" {
			query = append(query, [2]string{"marker", page.NextMarker})
		}
		links = append(links, pageLink{Rel: "next", Href: endpoint + "?" + encodePageQuery(query)})
	}
	if page.Previous {
		query := pageQuery(r.URL.RawQuery, "marker", "page_reverse")
		if page.PreviousMarker != "" {
			query = append(query, [2]string{"marker", page.PreviousMarker})
		}
		query = append(query, [2]string{"page_reverse", "True"})
		links = append(links, pageLink{Rel: "previous", Href: endpoint + "?" + encodePageQuery(query)})
	}
	return links
}

// shownLinks links the items a list returns. Neutron filters a page by policy
// before it builds the links.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L262-L276
func (h handler) shownLinks(r *http.Request, path string, shown []string) []pageLink {
	options, err := parsePageOptions(r.URL.Query())
	if err != nil || options.Limit <= 0 {
		return nil
	}
	full := len(shown) >= options.Limit
	page := app.PageLinks{Next: full || options.Reverse, Previous: full || !options.Reverse}
	if len(shown) > 0 {
		page.NextMarker, page.PreviousMarker = shown[len(shown)-1], shown[0]
	}
	return h.pageLinks(r, path, page)
}

func pageQuery(rawQuery string, omit ...string) [][2]string {
	var pairs [][2]string
	for part := range strings.SplitSeq(rawQuery, "&") {
		if part == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			continue
		}
		if !slices.Contains(omit, key) {
			pairs = append(pairs, [2]string{key, value})
		}
	}
	return pairs
}

func encodePageQuery(pairs [][2]string) string {
	encoded := make([]string, len(pairs))
	for i, pair := range pairs {
		encoded[i] = url.QueryEscape(pair[0]) + "=" + url.QueryEscape(pair[1])
	}
	return strings.Join(encoded, "&")
}

// parseLegacyListOptions reads sorting before pagination, the order of
// Neutron's extension controller, and writes its refusal.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L297-L309
func parseLegacyListOptions(w http.ResponseWriter, query url.Values, sortKeys ...string) (app.PageOptions, bool) {
	sorts, err := parseSort(query, sortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return app.PageOptions{}, false
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return app.PageOptions{}, false
	}
	options.Sort = sorts
	return options, true
}
