package image

import (
	"errors"
	"io"
	"mime"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageUploadBytes = 16 * 1024 * 1024

func (h handler) uploadImage(w http.ResponseWriter, r *http.Request, projectID string) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/octet-stream" {
		writeError(w, r, "Image upload requires application/octet-stream.", http.StatusUnsupportedMediaType)
		return
	}
	imageID := pathParam(r, "imageID")
	if err := h.service.CheckUpload(projectID, imageID); err != nil {
		writeUploadError(w, r, err)
		return
	}
	if r.ContentLength > maxImageUploadBytes {
		writeError(w, r, "Image upload exceeds 16 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageUploadBytes))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "Image upload exceeds 16 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image upload.", http.StatusBadRequest)
		return
	}
	if err := h.service.Upload(projectID, imageID, string(data)); err != nil {
		writeUploadError(w, r, err)
		return
	}
	writeNoContent(w)
}

func writeUploadError(w http.ResponseWriter, r *http.Request, err error) {
	var transition *app.StatusTransitionError
	switch {
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		writeError(w, r, "You are not permitted to upload data for this image.", http.StatusForbidden)
	case errors.As(err, &transition):
		writeError(w, r, transition.Error(), http.StatusConflict)
	case errors.Is(err, app.ErrImageUploadFormats):
		writeError(w, r, "Image upload requires disk and container formats.", http.StatusBadRequest)
	default:
		writeError(w, r, "Unable to save the image upload.", http.StatusInternalServerError)
	}
}
