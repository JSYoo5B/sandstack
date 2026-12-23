package network

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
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
		value := last("limit")
		var err error
		limit, err = strconv.Atoi(strings.TrimSpace(value))
		if err != nil || limit < 0 {
			return app.PageOptions{}, fmt.Errorf(
				"Bad limit request: Limit must be an integer 0 or greater and not '%s'.", value)
		}
	}
	return app.PageOptions{
		Marker:  last("marker"),
		Limit:   limit,
		Reverse: strings.EqualFold(last("page_reverse"), "true"),
	}, nil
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
