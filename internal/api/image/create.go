package image

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageCreateBody = 64 * 1024

var (
	errImageCreate  = errors.New("expected a named image with optional bare container and qcow2 disk formats")
	errImageMinimum = errors.New("image capacity minimums must be nonnegative integers")
)

func (h handler) createImage(w http.ResponseWriter, r *http.Request, projectID string) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			writeError(w, r, "Image creation requires application/json.", http.StatusUnsupportedMediaType)
			return
		}
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageCreateBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image create request is too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image create request.", http.StatusBadRequest)
		return
	}
	options, err := parseImageCreate(data)
	if err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	image, err := h.service.Create(projectID, options)
	switch {
	case errors.Is(err, app.ErrImagePublicize):
		writeError(w, r, "You are not authorized to complete publicize_image action.", http.StatusForbidden)
	case err != nil:
		writeError(w, r, "Unable to create the image.", http.StatusInternalServerError)
	default:
		body := describeImage(image)
		w.Header().Set("Location", h.endpointURL(r, body.Self))
		w.Header().Set(importMethodsHeader, strings.Join(app.ImportMethods(), ","))
		writeJSON(w, http.StatusCreated, body)
	}
}

func parseImageCreate(data []byte) (app.CreateOptions, error) {
	var fields map[string]json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil || fields == nil {
		return app.CreateOptions{}, errImageCreate
	}
	var options app.CreateOptions
	for field, raw := range fields {
		switch field {
		case "protected", "os_hidden":
			value, err := parseImageBoolean(raw, field)
			if err != nil {
				return app.CreateOptions{}, err
			}
			if field == "protected" {
				options.Protected = *value
			} else {
				options.Hidden = *value
			}
			continue
		case "min_disk", "min_ram":
			var minimum *int
			if json.Unmarshal(raw, &minimum) != nil || minimum == nil || *minimum < 0 {
				return app.CreateOptions{}, errImageMinimum
			}
			if field == "min_disk" {
				options.MinDiskGiB = *minimum
			} else {
				options.MinRAMMiB = *minimum
			}
			continue
		}
		var value *string
		if err := json.Unmarshal(raw, &value); err != nil {
			return app.CreateOptions{}, errImageCreate
		}
		switch field {
		case "name":
			if value == nil || *value == "" || utf8.RuneCountInString(*value) > maxImageTextLength {
				return app.CreateOptions{}, errImageCreate
			}
			options.Name = *value
		case "visibility":
			if value == nil || !imageVisibilities[*value] {
				return app.CreateOptions{}, errImageVisibility
			}
			options.Visibility = *value
		case "container_format":
			if value != nil && *value != fixtureContainerFormat {
				return app.CreateOptions{}, errImageCreate
			}
			if value != nil {
				options.ContainerFormat = *value
			}
		case "disk_format":
			if value != nil && *value != fixtureDiskFormat {
				return app.CreateOptions{}, errImageCreate
			}
			if value != nil {
				options.DiskFormat = *value
			}
		default:
			return app.CreateOptions{}, errImageCreate
		}
	}
	if options.Name == "" {
		return app.CreateOptions{}, errImageCreate
	}
	return options, nil
}
