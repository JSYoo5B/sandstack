package image

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	imageListPath         = Path + "/images"
	defaultImagePageLimit = 25
	maxImagePageLimit     = 1000
)

var imageMemberStatuses = map[string]bool{
	domain.MemberPending:  true,
	domain.MemberAccepted: true,
	domain.MemberRejected: true,
	app.MemberStatusAll:   true,
}

type imageListBody struct {
	Images []imageBody `json:"images"`
	First  string      `json:"first"`
	Next   string      `json:"next,omitempty"`
	Schema string      `json:"schema"`
}

type imageListOptions struct {
	filter app.ListFilter
	marker *string
	limit  int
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

	page, err := h.service.ListPage(projectID, options.filter, options.marker, options.limit)
	switch {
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

	for _, field := range []string{"owner", "container_format", "disk_format"} {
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

func parseImageListQuery(query url.Values) (imageListOptions, error) {
	options := imageListOptions{limit: defaultImagePageLimit}
	for field, values := range query {
		if field == "owner" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image owner filter requires a value")
			}
			owner := values[len(values)-1]
			options.filter.Owner = &owner
			continue
		}
		if field == "container_format" || field == "disk_format" {
			if len(values) == 0 {
				return imageListOptions{}, errors.New("image format filters require a value")
			}
			formats, err := parseImageStringFilter(values[len(values)-1])
			if err != nil {
				return imageListOptions{}, err
			}
			if field == "container_format" {
				options.filter.ContainerFormats = formats
			} else {
				options.filter.DiskFormats = formats
			}
			continue
		}
		if field == "tag" {
			for _, value := range values {
				options.filter.Tags = append(options.filter.Tags, strings.TrimSpace(value))
			}
			continue
		}
		if len(values) != 1 {
			return imageListOptions{}, errors.New("image list parameters accept one value each")
		}
		value := values[0]
		switch field {
		case "id":
			ids, err := parseImageIDFilter(value)
			if err != nil {
				return imageListOptions{}, err
			}
			options.filter.IDs = ids
			continue
		case "limit":
			limit, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || limit < 0 {
				return imageListOptions{}, errors.New("the image list limit must be a nonnegative integer")
			}
			options.limit = min(limit, maxImagePageLimit)
			continue
		case "marker":
			options.marker = &value
			continue
		case "visibility":
			if value != app.VisibilityAll && !imageVisibilities[value] {
				return imageListOptions{}, errors.New("invalid visibility value: " + value)
			}
			options.filter.Visibility = &value
			continue
		case "os_hidden":
			hidden := strings.ToLower(value)
			if hidden != "true" && hidden != "false" {
				return imageListOptions{}, fmt.Errorf(
					"Invalid value '%s' for 'os_hidden' filter. Valid values are 'true' or 'false'.", hidden,
				)
			}
			options.filter.Hidden = hidden == "true"
			continue
		case "member_status":
			if !imageMemberStatuses[value] {
				return imageListOptions{}, errors.New("invalid status: " + value)
			}
			options.filter.MemberStatus = value
			continue
		}
		if operator, threshold, present := strings.Cut(value, ":"); present {
			if operator != "eq" {
				return imageListOptions{}, errors.New("image lists support only equality comparisons")
			}
			value = threshold
		}
		switch field {
		case "name":
			options.filter.Name = &value
		case "status":
			options.filter.Status = &value
		default:
			return imageListOptions{}, errors.New("the image list query contains an unsupported parameter")
		}
	}
	return options, nil
}
