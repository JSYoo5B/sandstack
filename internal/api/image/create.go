package image

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageCreateBody = 64 * 1024

var (
	errImageCreate  = errors.New("expected a named image with optional supported container and disk formats")
	errImageMinimum = errors.New("image capacity minimums must be nonnegative integers")
)

func (h handler) createImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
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
	var permission *imagePatchPermissionError
	var reserved *reservedPropertyError
	switch {
	case errors.As(err, &permission):
		writeError(w, r, err.Error(), http.StatusForbidden)
		return
	case errors.As(err, &reserved):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
		return
	case err != nil:
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	image, err := h.service.CreateImage(caller, options)
	var ownerForbidden *app.OwnerCreateForbiddenError
	var quota *app.PropertyQuotaError
	switch {
	case errors.As(err, &quota):
		writeError(w, r, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.As(err, &ownerForbidden):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
	case writePolicyError(w, r, err):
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
	if err := checkDisallowedAttributes(fields); err != nil {
		return app.CreateOptions{}, err
	}
	var options app.CreateOptions
	var custom []string
	for _, field := range objectKeys(data) {
		raw := fields[field]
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
		case "owner":
			owner, err := parseImageOwner(raw)
			if err != nil {
				return app.CreateOptions{}, err
			}
			options.Owner = owner
			continue
		case "container_format", "disk_format":
			format, err := parseImageFormat(raw, field)
			if err != nil {
				return app.CreateOptions{}, err
			}
			if format != nil && field == "container_format" {
				options.ContainerFormat = *format
			} else if format != nil {
				options.DiskFormat = *format
			}
			continue
		case "name", "visibility":
		case "id", "tags":
			return app.CreateOptions{}, errImageCreate
		case "os_hash_algo", "os_hash_value":
			continue
		default:
			if !slices.Contains(readOnlyCreateAttributes, field) && field != "locations" {
				custom = append(custom, field)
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
		}
	}
	properties, err := parseCreateProperties(custom, fields)
	if err != nil {
		return app.CreateOptions{}, err
	}
	options.Properties = properties
	for _, name := range readOnlyCreateAttributes {
		if _, found := fields[name]; found {
			return app.CreateOptions{}, &imagePatchPermissionError{name: name, reason: "read-only"}
		}
	}
	if _, found := fields["locations"]; found {
		return app.CreateOptions{}, &imagePatchPermissionError{name: "locations", reason: "reserved"}
	}
	if options.Name == "" {
		return app.CreateOptions{}, errImageCreate
	}
	if err := validateEncryption(options); err != nil {
		return app.CreateOptions{}, err
	}
	return options, nil
}
