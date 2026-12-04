package image

import (
	"errors"
	"io"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageUploadBytes = 16 * 1024 * 1024

func (h handler) uploadImage(w http.ResponseWriter, r *http.Request, projectID string) {
	if !acceptsImageData(w, r) {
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

func acceptsImageData(w http.ResponseWriter, r *http.Request) bool {
	contentType := r.Header.Values("Content-Type")
	if len(contentType) == 0 {
		writeUnsupportedMedia(w, r, "${CONTENT_TYPE}", "Invalid content type None")
		return false
	}
	mediaType, _, _ := strings.Cut(contentType[0], ";")
	mediaType = strings.TrimSpace(mediaType)
	if mediaType != "application/octet-stream" {
		writeUnsupportedMedia(w, r, contentType[0], "Invalid content type "+mediaType)
		return false
	}
	return true
}

func writeUploadError(w http.ResponseWriter, r *http.Request, err error) {
	var transition *app.StatusTransitionError
	var invalid *app.InvalidImageDataError
	switch {
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		writeError(w, r, "You are not permitted to upload data for this image.", http.StatusForbidden)
	case errors.As(err, &transition):
		writeError(w, r, transition.Error(), http.StatusConflict)
	case errors.As(err, &invalid):
		writeUnsupportedMedia(w, r, r.Header.Get("Content-Type"), invalid.Error())
	case errors.Is(err, app.ErrImageUploadFormats):
		writeError(w, r, "Image upload requires disk and container formats.", http.StatusBadRequest)
	default:
		writeError(w, r, "Unable to save the image upload.", http.StatusInternalServerError)
	}
}
