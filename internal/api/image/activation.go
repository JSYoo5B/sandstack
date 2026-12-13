package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) deactivateImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	h.changeActivation(w, r, caller, "deactivate", h.service.Deactivate)
}

func (h handler) reactivateImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	h.changeActivation(w, r, caller, "reactivate", h.service.Reactivate)
}

func (h handler) changeActivation(
	w http.ResponseWriter, r *http.Request, caller app.Caller, action string,
	change func(app.Caller, string) error,
) {
	if r.ContentLength != 0 {
		writeError(w, r, "A body is not expected with this request.", http.StatusBadRequest)
		return
	}
	imageID := pathParam(r, "imageID")
	err := change(caller, imageID)
	var status *app.ActivationStatusError
	switch {
	case err == nil:
		writeNoContent(w)
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+imageID, http.StatusNotFound)
	case errors.As(err, &status):
		writeError(w, r, status.Error(), http.StatusForbidden)
	default:
		writeError(w, r, "Unable to "+action+" the image.", http.StatusInternalServerError)
	}
}
