package volume

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

func (h handler) registerSummaryRoutes(router chi.Router) {
	router.Get(volumesPath+"/summary", h.withProject(fromVersion(3, 12, h.showVolumeSummary)))
}

func (h handler) showVolumeSummary(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeGetAllPolicy) {
		return
	}
	summary := h.service.Summarize(projectID)
	if h.isAdmin(r) {
		if refuseUndecodableQuery(w, r) {
			return
		}
		query := webob.Query(r.URL.RawQuery)
		allTenants, ok := queryBool(w, query, "all_tenants")
		if !ok {
			return
		}
		if allTenants {
			summary = h.service.SummarizeAll()
		}
	}
	body := map[string]any{
		"total_count": summary.Count,
		"total_size":  summary.Size,
	}
	if volumeVersion(r).AtLeast(3, 36) {
		body["metadata"] = summary.Metadata
	}
	writeJSON(w, http.StatusOK, map[string]any{"volume-summary": body})
}
