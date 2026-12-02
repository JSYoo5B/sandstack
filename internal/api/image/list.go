package image

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const imageListPath = Path + "/images"

type imageListBody struct {
	Images []imageBody `json:"images"`
	First  string      `json:"first"`
	Next   string      `json:"next,omitempty"`
	Schema string      `json:"schema"`
}

func (h handler) listImages(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "The image list query is malformed.", http.StatusBadRequest)
		return
	}
	options, err := parseImageListQuery(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	page, err := h.service.GetListPage(projectID, app.PageOptions{
		Filter: options.filter, Marker: options.marker, Limit: options.limit, Sort: options.sort,
	})
	switch {
	case errors.Is(err, app.ErrListUnavailable):
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Image list is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	case errors.Is(err, app.ErrImageNotFound):
		http.Error(w, "The image list marker could not be found.", http.StatusBadRequest)
		return
	case errors.Is(err, app.ErrImageMarkerForbidden):
		http.Error(w, "The image list marker is not accessible.", http.StatusForbidden)
		return
	case err != nil:
		http.Error(w, "Unable to list images.", http.StatusInternalServerError)
		return
	}

	for _, field := range []string{
		"name", "status", "owner", "container_format", "disk_format", "protected",
		"size_min", "size_max", "os_distro", "os_version", "updated_at", "created_at",
	} {
		if values := query[field]; len(values) > 0 {
			query.Set(field, values[len(values)-1])
		}
	}
	query.Del("marker")
	first := imageListPath
	if encoded := query.Encode(); encoded != "" {
		first += "?" + encoded
	}
	response := imageListBody{
		Images: make([]imageBody, len(page.Images)),
		First:  first,
		Schema: imageListSchemaPath,
	}
	if page.NextMarker != "" {
		query.Set("marker", page.NextMarker)
		// Glance next links are relative to the Image endpoint's unversioned base.
		response.Next = strings.TrimPrefix(imageListPath, CatalogPath) + "?" + query.Encode()
	}
	for i, image := range page.Images {
		response.Images[i] = describeImage(image)
	}
	writeJSON(w, http.StatusOK, response)
}
