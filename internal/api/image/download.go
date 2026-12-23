package image

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const storeSelectionMessage = "Store selection for download is not available when multiple backends are not enabled."

func (h handler) downloadImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	state, err := h.service.CheckDownload(caller, imageID)
	if err != nil {
		writeDownloadError(w, r, err)
		return
	}
	if prefersStores(r) {
		if err := h.service.CheckStoreSelection(caller, imageID); err != nil {
			writeDownloadError(w, r, err)
			return
		}
		writeError(w, r, storeSelectionMessage, http.StatusBadRequest)
		return
	}
	selection, valid := resolveDownloadRange(w, r, state)
	if !valid {
		return
	}
	data, checksum, stored, err := h.service.DownloadImage(caller, imageID)
	if err != nil {
		writeDownloadError(w, r, err)
		return
	}
	if !stored {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if selection != nil && len(data) != state.Size {
		selection, valid = resolveDownloadRange(w, r, app.DownloadState{Size: len(data), Sized: true})
		if !valid {
			return
		}
	}
	writeImageData(w, data, checksum, selection)
}

// prefersStores reports a store selection, which Glance reads from the last
// prefer parameter.
func prefersStores(r *http.Request) bool {
	values := readImageListParams(r.URL.RawQuery).values["prefer"]
	if len(values) == 0 {
		return false
	}
	return slices.ContainsFunc(strings.Split(values[len(values)-1], ","), func(store string) bool {
		return strings.TrimSpace(store) != ""
	})
}

type downloadRange struct {
	start int
	end   int
}

// resolveDownloadRange applies Glance's Range and legacy Content-Range request
// headers. An image without a size fails Glance's comparison with 500.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L325-L377
func resolveDownloadRange(w http.ResponseWriter, r *http.Request, state app.DownloadState) (*downloadRange, bool) {
	ranges := r.Header.Values("Range")
	if len(ranges) == 0 {
		return resolveContentRange(w, r, state)
	}
	if len(ranges) > 1 || strings.Contains(ranges[0], ",") {
		writeError(w, r, "Requests with multiple ranges are not supported in Glance. "+
			"You may make multiple single-range requests instead.", http.StatusBadRequest)
		return nil, false
	}
	start, end, err := parseByteRange(ranges[0], state.Size)
	if !state.Sized && !errors.Is(err, errInvalidRangeHeader) {
		writeError(w, r, errImageServer.Error(), http.StatusInternalServerError)
		return nil, false
	}
	if err != nil {
		writeRangeRefusal(w, r, err)
		return nil, false
	}
	return &downloadRange{start: start, end: end}, true
}

func resolveContentRange(w http.ResponseWriter, r *http.Request, state app.DownloadState) (*downloadRange, bool) {
	values := r.Header.Values("Content-Range")
	if len(values) == 0 {
		return nil, true
	}
	start, end, err := parseContentRange(values[0], state)
	switch {
	case errors.Is(err, errImageServer):
		writeError(w, r, err.Error(), http.StatusInternalServerError)
	case err != nil:
		writeRangeRefusal(w, r, err)
	default:
		return &downloadRange{start: start, end: end}, true
	}
	return nil, false
}

func writeRangeRefusal(w http.ResponseWriter, r *http.Request, err error) {
	writeErrorDetail(w, r, "The Range requested is not available.", err.Error(),
		http.StatusRequestedRangeNotSatisfiable)
}

func writeDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+pathParam(r, "imageID"), http.StatusNotFound)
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
		length := selection.end - selection.start + 1
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(length))
		w.Header().Set("Content-MD5", checksum)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, data[selection.start:min(selection.end+1, len(data))])
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Content-MD5", checksum)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, data)
}
