package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) deleteImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	err := h.service.DeleteImage(caller, imageID)
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Failed to find image "+imageID+" to delete", http.StatusNotFound)
	case errors.Is(err, app.ErrImageProtected):
		writeError(w, r, "Image "+imageID+" is protected and cannot be deleted.", http.StatusForbidden)
	case err != nil:
		writeError(w, r, "Unable to delete the image.", http.StatusInternalServerError)
	default:
		writeNoContent(w)
	}
}
