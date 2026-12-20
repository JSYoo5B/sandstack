package network

import (
	"errors"
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

var errRouterListAdminState = errors.New("the router list admin_state_up filter requires a boolean")

func parseRouterListQuery(query url.Values) (app.RouterListFilter, error) {
	for field := range query {
		switch field {
		case "id", "name", "description", "project_id", "tenant_id", "admin_state_up", "limit", "marker",
			"page_reverse", "sort_key", "sort_dir", "tags", "tags-any", "not-tags", "not-tags-any", "fields":
		default:
			return app.RouterListFilter{}, errors.New("the router list query contains an unsupported parameter")
		}
	}
	states, ok := parseBooleanFilters(query["admin_state_up"])
	if !ok {
		return app.RouterListFilter{}, errRouterListAdminState
	}
	return app.RouterListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		AdminStates:  states,
		Tags:         parseTagFilter(query),
	}, nil
}
