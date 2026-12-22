package network

import (
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func parseRouterListQuery(query url.Values) (app.RouterListFilter, error) {
	states, err := parseNativeBooleanFilters(query["admin_state_up"])
	if err != nil {
		return app.RouterListFilter{}, err
	}
	return app.RouterListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		Revisions:    parseRevisionFilter(query),
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		AdminStates:  states,
		Tags:         parseTagFilter(query),
	}, nil
}
