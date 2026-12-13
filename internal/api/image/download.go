package image

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) downloadImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	size, err := h.service.CheckDownload(caller, imageID)
	if err != nil {
		writeDownloadError(w, r, err)
		return
	}
	if len(r.Header.Values("Content-Range")) != 0 {
		writeError(w, r, "Use Range to request part of an image.", http.StatusBadRequest)
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, r, "Image downloads require an empty query string.", http.StatusBadRequest)
		return
	}
	selection, valid := resolveDownloadRange(w, r, r.Header.Values("Range"), size)
	if !valid {
		return
	}
	data, checksum, err := h.service.DownloadImage(caller, imageID)
	if err != nil {
		writeDownloadError(w, r, err)
		return
	}
	if selection != nil && len(data) != size {
		selection, valid = resolveDownloadRange(w, r, r.Header.Values("Range"), len(data))
		if !valid {
			return
		}
	}
	writeImageData(w, data, checksum, selection)
}

type downloadRange struct {
	start int
	end   int
}

func resolveDownloadRange(w http.ResponseWriter, r *http.Request, ranges []string, size int) (*downloadRange, bool) {
	if len(ranges) == 0 {
		return nil, true
	}
	if len(ranges) > 1 || strings.Contains(ranges[0], ",") {
		writeError(w, r, "Requests with multiple ranges are not supported in Glance. "+
			"You may make multiple single-range requests instead.", http.StatusBadRequest)
		return nil, false
	}
	start, end, err := parseByteRange(ranges[0], size)
	if err != nil {
		writeErrorDetail(w, r, "The Range requested is not available.", err.Error(),
			http.StatusRequestedRangeNotSatisfiable)
		return nil, false
	}
	return &downloadRange{start: start, end: end}, true
}

func writeDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrImageDeactivated):
		writeError(w, r, "The requested image has been deactivated. Image data download is forbidden.", http.StatusForbidden)
	case errors.Is(err, app.ErrDownloadUnavailable):
		writeError(w, r, "Image data is temporarily unavailable.", http.StatusServiceUnavailable)
	default:
		writeError(w, r, "Unable to read image data.", http.StatusInternalServerError)
	}
}

func writeImageData(w http.ResponseWriter, data, checksum string, selection *downloadRange) {
	status := http.StatusOK
	switch {
	case selection != nil:
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", selection.start, selection.end, len(data)))
		data = data[selection.start : selection.end+1]
	case len(data) == 0 && checksum == "":
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Content-MD5", checksum)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, data)
}
