package image

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const MaxUploadBytes = 16 * 1024 * 1024

var imageSizePattern = regexp.MustCompile(`^\s*[+-]?\d(_?\d)*\s*$`)

func (h handler) uploadImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	if !acceptsImageData(w, r) {
		return
	}
	imageID := pathParam(r, "imageID")
	if err := h.service.CheckUpload(caller, imageID); err != nil {
		writeUploadError(w, r, err)
		return
	}
	if r.ContentLength > MaxUploadBytes {
		writeError(w, r, "Image upload exceeds 16 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxUploadBytes))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "Image upload exceeds 16 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image upload.", http.StatusBadRequest)
		return
	}
	if err := h.service.UploadImage(caller, imageID, string(data)); err != nil {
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
	sizes := r.Header.Values("X-Openstack-Image-Size")
	if len(sizes) != 0 && !imageSizePattern.MatchString(strings.Join(sizes, ",")) {
		writeError(w, r, "Invalid or missing image size in request headers.", http.StatusBadRequest)
		return false
	}
	return true
}

func writeUploadError(w http.ResponseWriter, r *http.Request, err error) {
	var transition *app.StatusTransitionError
	var invalid *app.InvalidImageDataError
	var formats *app.MissingFormatsError
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+pathParam(r, "imageID"), http.StatusNotFound)
	case errors.As(err, &transition):
		writeError(w, r, transition.Error(), http.StatusConflict)
	case errors.As(err, &invalid):
		writeUnsupportedMedia(w, r, r.Header.Get("Content-Type"), invalid.Error())
	case errors.As(err, &formats):
		writeError(w, r, formats.Error(), http.StatusBadRequest)
	default:
		writeError(w, r, "Unable to save the image upload.", http.StatusInternalServerError)
	}
}
