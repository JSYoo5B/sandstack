package image

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	MaxUploadBytes = 16 * 1024 * 1024

	storeChunkBytes = 64 * 1024
	imageTooLarge   = "The incoming image is too large: The provided image is too large."
)

var imageSizePattern = regexp.MustCompile(`^\s*[+-]?\d(_?\d)*\s*$`)

func (h handler) uploadImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	declaredSize, accepted := acceptsImageData(w, r)
	if !accepted {
		return
	}
	imageID := pathParam(r, "imageID")
	if err := h.service.CheckUpload(caller, imageID); err != nil {
		writeUploadError(w, r, err)
		return
	}
	data, received := h.receiveImageData(w, r, imageID, declaredSize)
	if !received {
		return
	}
	if err := h.service.UploadImage(caller, imageID, data); err != nil {
		writeUploadError(w, r, err)
		return
	}
	writeNoContent(w)
}

// receiveImageData reads the payload, or restores the image and answers when its size is refused.
func (h handler) receiveImageData(w http.ResponseWriter, r *http.Request, imageID string, declared *big.Int) (string, bool) {
	received := r.ContentLength
	var data []byte
	var err error
	if received <= MaxUploadBytes {
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, MaxUploadBytes))
		received = int64(len(data))
	}
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		err = nil
		received = MaxUploadBytes + 1
	}
	message, status := "", http.StatusBadRequest
	switch {
	case err != nil:
		message = "Unable to read the image data."
	case declared.Cmp(big.NewInt(MaxUploadBytes)) < 0 || received <= MaxUploadBytes:
		message = sizeMismatch(declared, received)
	}
	if message == "" && received > MaxUploadBytes {
		message, status = imageTooLarge, http.StatusRequestEntityTooLarge
	}
	if message != "" {
		h.service.RestoreQueued(imageID)
		writeError(w, r, message, status)
		return "", false
	}
	return string(data), true
}

// sizeMismatch describes received data that differs from a declared size, where zero declares none.
// https://github.com/openstack/glance_store/blob/b2a68a286e2e52431b7ff89849aadb62e8e57a61/glance_store/_drivers/filesystem.py#L677-L718
func sizeMismatch(declared *big.Int, received int64) string {
	total := big.NewInt(received)
	if declared.Sign() == 0 || declared.Cmp(total) == 0 {
		return ""
	}
	if received == 0 || declared.Cmp(total) > 0 {
		return fmt.Sprintf("Size mismatch: expected %d bytes, got %d bytes", declared, received)
	}
	var expected int64
	if declared.Sign() > 0 {
		expected = declared.Int64()
	}
	refusedAt := min((expected/storeChunkBytes+1)*storeChunkBytes, received)
	return fmt.Sprintf("Size exceeds: expected %d bytes, got %d bytes", declared, refusedAt)
}

// acceptsImageData returns the size that the request declares apart from its content length, or zero.
func acceptsImageData(w http.ResponseWriter, r *http.Request) (*big.Int, bool) {
	contentType := r.Header.Values("Content-Type")
	if len(contentType) == 0 {
		writeUnsupportedMedia(w, r, "${CONTENT_TYPE}", "Invalid content type None")
		return nil, false
	}
	mediaType, _, _ := strings.Cut(contentType[0], ";")
	mediaType = strings.TrimSpace(mediaType)
	if mediaType != "application/octet-stream" {
		writeUnsupportedMedia(w, r, contentType[0], "Invalid content type "+mediaType)
		return nil, false
	}
	sizes := r.Header.Values("X-Openstack-Image-Size")
	size := new(big.Int)
	if len(sizes) == 0 {
		return size, true
	}
	text := strings.Join(sizes, ",")
	if !imageSizePattern.MatchString(text) {
		writeError(w, r, "Invalid or missing image size in request headers.", http.StatusBadRequest)
		return nil, false
	}
	size.SetString(strings.ReplaceAll(strings.TrimSpace(text), "_", ""), 10)
	return size, true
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
