package network

import (
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (h handler) changeRouterRoutes(action string, change func(projectID, routerID string, routes []domain.RouterRoute) (domain.Router, error)) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "router routes")
		if !ok {
			return
		}
		routes, err := parseRouterRouteAction(data)
		if err != nil {
			writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		routerID := pathParam(r, "routerID")
		acting, ok := h.authorizeRouterAction(w, r, projectID, routerID, action)
		if !ok {
			return
		}
		router, err := change(acting, routerID, routes)
		if err != nil {
			writeRouterError(w, routerID, err)
			return
		}
		writeJSON(w, http.StatusOK, routerResponse{Router: h.describeRouter(router)})
	}
}
