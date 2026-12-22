package identity

import (
	"net/http"
	"net/url"
	"strconv"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func pageRequest(query url.Values) appidentity.PageRequest {
	return appidentity.PageRequest{Marker: query.Get("marker"), Limit: query.Get("limit")}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L736-L757
func (h handler) pageLinks(r *http.Request, lastID string, page appidentity.ListPage) projectListLinks {
	links := projectListLinks{Self: h.requestURL(r)}
	if page.Truncated && lastID != "" {
		next := h.endpointURL(r, r.URL.Path) + "?" + queryPairsOf(orderedQuery(r.URL.RawQuery)).with(
			"marker", lastID, "limit", strconv.Itoa(*page.Limit),
		)
		links.Next = &next
	}
	return links
}

func lastID[T any](records []T, id func(T) string) string {
	if len(records) == 0 {
		return ""
	}
	return id(records[len(records)-1])
}

func truncatedFlag(page appidentity.ListPage) *bool {
	if !page.Truncated {
		return nil
	}
	return &page.Truncated
}
