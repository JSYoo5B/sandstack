package network

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (h handler) changeRouterRoutes(action string, change func(string, string, []domain.RouterRoute, ...*app.RevisionMatch) (domain.Router, error)) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "router routes")
		if !ok {
			return
		}
		unreadable := routerRouteActionUnreadable(data)
		routes, err := parseRouterRouteAction(data)
		if err != nil && !unreadable {
			writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		w, ifMatch, ok := constrainRevision(w, r)
		if !ok {
			return
		}
		routerID := pathParam(r, "routerID")
		acting, ok := h.authorizeRouterAction(w, r, projectID, routerID, action)
		if !ok {
			return
		}
		if unreadable {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		router, err := change(acting, routerID, routes, ifMatch)
		if err != nil {
			writeRouterError(w, routerID, err)
			return
		}
		writeJSON(w, http.StatusOK, routerResponse{Router: h.describeRouter(router, h.policyCaller(r))})
	}
}
