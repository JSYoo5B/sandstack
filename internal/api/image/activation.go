package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) deactivateImage(w http.ResponseWriter, r *http.Request, projectID string) {
	h.changeActivation(w, r, projectID, "deactivate", h.service.Deactivate)
}

func (h handler) reactivateImage(w http.ResponseWriter, r *http.Request, projectID string) {
	h.changeActivation(w, r, projectID, "reactivate", h.service.Reactivate)
}

func (h handler) changeActivation(
	w http.ResponseWriter, r *http.Request, projectID, action string,
	change func(projectID, imageID string) error,
) {
	if r.ContentLength != 0 {
		http.Error(w, "A body is not expected with this request.", http.StatusBadRequest)
		return
	}
	imageID := pathParam(r, "imageID")
	err := change(projectID, imageID)
	var status *app.ActivationStatusError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, app.ErrImageNotFound):
		http.Error(w, "No image found with ID "+imageID, http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		http.Error(w, "You are not authorized to complete "+action+" action.", http.StatusForbidden)
	case errors.As(err, &status):
		http.Error(w, status.Error(), http.StatusForbidden)
	default:
		http.Error(w, "Unable to "+action+" the image.", http.StatusInternalServerError)
	}
}
