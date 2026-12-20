package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

type locationBody struct {
	URL      string         `json:"url"`
	Metadata map[string]any `json:"metadata"`
}

func (h handler) listLocations(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	locations, err := h.service.FetchLocations(caller, imageID)
	switch {
	case err == nil:
	case writePolicyError(w, r, err):
		return
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+imageID, http.StatusNotFound)
		return
	default:
		writeError(w, r, "Unable to fetch the image locations.", http.StatusInternalServerError)
		return
	}
	body := make([]locationBody, 0, len(locations))
	for _, location := range locations {
		body = append(body, locationBody{URL: location.URL, Metadata: location.Metadata})
	}
	writeJSON(w, http.StatusOK, body)
}
