package identity

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func requestQuery(r *http.Request) url.Values {
	query := url.Values{}
	for _, pair := range orderedQuery(r.URL.RawQuery) {
		query.Add(pair[0], pair[1])
	}
	return query
}

func queryKeys(r *http.Request) []string {
	var keys []string
	seen := map[string]bool{}
	for _, pair := range orderedQuery(r.URL.RawQuery) {
		if !seen[pair[0]] {
			seen[pair[0]] = true
			keys = append(keys, pair[0])
		}
	}
	return keys
}

func orderedListFilters(r *http.Request, supported ...string) appidentity.ListFilters {
	return appidentity.NewOrderedListFilters(queryKeys(r), requestQuery(r), supported...)
}

func orderedInexactFilters(r *http.Request, supported ...string) []appidentity.ListFilter {
	keys := slices.DeleteFunc(queryKeys(r), func(key string) bool { return !strings.Contains(key, "__") })
	return appidentity.NewOrderedListFilters(keys, requestQuery(r), supported...).Filters
}

// Keystone reads request.args, whose parse_qsl keeps malformed percent escapes
// and semicolons that net/url drops together with their parameter.
// https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/sansio/request.py#L171-L177
func orderedQuery(raw string) [][2]string {
	var pairs [][2]string
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		pairs = append(pairs, [2]string{decodeOAuth2FormValue(key), decodeOAuth2FormValue(value)})
	}
	return pairs
}
