package volume

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

type resourceFilterBody struct {
	Resource string   `json:"resource"`
	Filters  []string `json:"filters"`
}

func (h handler) registerResourceFilterRoutes(router chi.Router) {
	router.Get(projectPath+"/resource_filters", h.withAnyScope(fromVersion(3, 33, h.listResourceFilters)))
}

func (h handler) listResourceFilters(w http.ResponseWriter, r *http.Request, _ string) {
	var resource string
	if refuseUndecodableQuery(w, r) {
		return
	}
	for _, param := range orderedQuery(r.URL.RawQuery) {
		if param.key == "resource" {
			resource = param.value
		}
	}
	bodies := []resourceFilterBody{}
	for _, entry := range resourceFilters {
		if resource == "" || entry.resource == resource {
			bodies = append(bodies, resourceFilterBody{Resource: entry.resource, Filters: entry.filters})
		}
	}
	writeJSON(w, http.StatusOK, struct {
		ResourceFilters []resourceFilterBody `json:"resource_filters"`
	}{ResourceFilters: bodies})
}
