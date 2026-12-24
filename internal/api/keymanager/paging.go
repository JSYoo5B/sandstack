package keymanager

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	defaultPageLimit = 10
	maxPageLimit     = 100
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/model/repositories.py#L242-L269
func pageBounds(query url.Values) (offset, limit int) {
	if value, ok := integers.Parse(query.Get("offset")); ok {
		// Atoi fails beyond the machine range, where the offset is ignored.
		if parsed, err := strconv.Atoi(value); err == nil {
			offset = max(parsed, 0)
		}
	}
	limit = defaultPageLimit
	if value, ok := integers.Parse(query.Get("limit")); ok {
		parsed, err := strconv.Atoi(value)
		switch {
		case err == nil:
			limit = min(max(parsed, 1), maxPageLimit)
		case strings.HasPrefix(value, "-"):
			limit = 1
		default:
			limit = maxPageLimit
		}
	}
	return offset, limit
}

// writePage answers with one page and links to its neighbours. An empty page has no links.
func writePage[T any](c *call, collection, path string, records []T, view func(T) map[string]any) error {
	offset, limit := pageBounds(c.r.URL.Query())
	total := len(records)
	page := records[min(offset, total):]
	page = page[:min(limit, len(page))]

	views := make([]map[string]any, len(page))
	for i, record := range page {
		views[i] = view(record)
	}
	body := map[string]any{collection: views, "total": total}
	if len(page) > 0 {
		link := func(offset int) string {
			target := fmt.Sprintf("%s?limit=%d&offset=%d", c.ref(path), limit, offset)
			if rest := otherParameters(c.r.URL.RawQuery); rest != "" {
				target += "&" + rest
			}
			return target
		}
		if offset > 0 {
			body["previous"] = link(max(offset-limit, 0))
		}
		if total > offset+limit {
			body["next"] = link(offset + limit)
		}
	}
	return c.json(http.StatusOK, body)
}

// otherParameters encodes the query without its paging, in request order.
func otherParameters(rawQuery string) string {
	var kept []string
	for _, pair := range strings.Split(rawQuery, "&") {
		name, value, _ := strings.Cut(pair, "=")
		name, nameErr := url.QueryUnescape(name)
		value, valueErr := url.QueryUnescape(value)
		if pair == "" || nameErr != nil || valueErr != nil || name == "limit" || name == "offset" {
			continue
		}
		kept = append(kept, url.QueryEscape(name)+"="+url.QueryEscape(value))
	}
	return strings.Join(kept, "&")
}
