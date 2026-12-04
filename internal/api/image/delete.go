package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) deleteImage(w http.ResponseWriter, r *http.Request, projectID string) {
	imageID := pathParam(r, "imageID")
	err := h.service.Delete(projectID, imageID)
	switch {
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Failed to find image "+imageID+" to delete", http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		writeError(w, r, "You are not authorized to complete delete_image action.", http.StatusForbidden)
	case errors.Is(err, app.ErrImageProtected):
		writeError(w, r, "Image "+imageID+" is protected and cannot be deleted.", http.StatusForbidden)
	case err != nil:
		writeError(w, r, "Unable to delete the image.", http.StatusInternalServerError)
	default:
		writeNoContent(w)
	}
}
