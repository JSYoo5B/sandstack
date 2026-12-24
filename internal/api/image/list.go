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

func (h handler) listImages(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	params, ok := decodeImageQuery(w, r)
	if !ok {
		return
	}
	options, err := parseImageListRequest(params)
	if err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	if err := addImageListConditions(&options.filter, params); err != nil {
		if writePolicyError(w, r, h.service.AuthorizeList(caller)) {
			return
		}
		status := http.StatusBadRequest
		if errors.Is(err, errImageServer) {
			status = http.StatusInternalServerError
		}
		writeError(w, r, err.Error(), status)
		return
	}

	page, err := h.service.GetListPage(caller, app.PageOptions{
		Filter: options.filter, Marker: options.marker, Limit: options.limit, Sort: options.sort,
	})
	switch {
	case writePolicyError(w, r, err):
		return
	case errors.Is(err, app.ErrListUnavailable):
		w.Header().Set("Cache-Control", "no-store")
		writeError(w, r, "Image list is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+*options.marker, http.StatusBadRequest)
		return
	case errors.Is(err, app.ErrImageMarkerForbidden):
		writeError(w, r, "Forbidding request, image "+*options.marker+" not visible", http.StatusForbidden)
		return
	case err != nil:
		writeError(w, r, "Unable to list images.", http.StatusInternalServerError)
		return
	}

	links := newListLinkQuery(r.URL.RawQuery)
	first := apiLink(imageListPath)
	if encoded := links.encode(""); encoded != "" {
		first += "?" + encoded
	}
	response := imageListBody{
		Images: make([]imageBody, len(page.Images)),
		First:  first,
		Schema: apiLink(imageListSchemaPath),
	}
	if page.NextMarker != "" {
		response.Next = apiLink(imageListPath) + "?" + links.encode(page.NextMarker)
	}
	for i, image := range page.Images {
		response.Images[i] = describeImage(image)
	}
	writeJSON(w, http.StatusOK, response)
}

type listLinkQuery struct {
	keys   []string
	values map[string]string
}

func newListLinkQuery(raw string) listLinkQuery {
	links := listLinkQuery{values: map[string]string{}}
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(rawKey)
		value, valueErr := url.QueryUnescape(rawValue)
		if keyErr != nil || valueErr != nil || key == "marker" {
			continue
		}
		if _, seen := links.values[key]; !seen {
			links.keys = append(links.keys, key)
		}
		links.values[key] = value
	}
	return links
}

func (q listLinkQuery) encode(marker string) string {
	parts := make([]string, 0, len(q.keys)+1)
	for _, key := range q.keys {
		parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(q.values[key]))
	}
	if marker != "" {
		parts = append(parts, "marker="+url.QueryEscape(marker))
	}
	return strings.Join(parts, "&")
}
