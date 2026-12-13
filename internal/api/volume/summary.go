package volume

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func (h handler) registerSummaryRoutes(router chi.Router) {
	router.Get(volumesPath+"/summary", h.withProject(fromVersion(3, 12, h.showVolumeSummary)))
}

func (h handler) showVolumeSummary(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeGetAllPolicy) {
		return
	}
	summary := h.service.Summarize(projectID)
	body := map[string]any{
		"total_count": summary.Count,
		"total_size":  summary.Size,
	}
	if volumeVersion(r).AtLeast(3, 36) {
		body["metadata"] = summary.Metadata
	}
	writeJSON(w, http.StatusOK, map[string]any{"volume-summary": body})
}
