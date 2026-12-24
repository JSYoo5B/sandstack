package identity

import (
	"net/http"
	"net/url"
	"strings"
)

func requestQuery(r *http.Request) url.Values {
	query := url.Values{}
	for _, pair := range orderedQuery(r.URL.RawQuery) {
		query.Add(pair[0], pair[1])
	}
	return query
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
