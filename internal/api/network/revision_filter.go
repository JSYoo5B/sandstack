package network

import (
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

func parseRevisionFilter(query url.Values) app.RevisionFilter {
	var filter app.RevisionFilter
	for _, value := range query["revision_number"] {
		if value == "" {
			continue
		}
		if canonical, ok := integers.Parse(value); ok {
			value = canonical
		}
		filter = append(filter, value)
	}
	return filter
}
