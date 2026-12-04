package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const imagePatchType = "application/openstack-images-v2.1-json-patch"
const maxImagePatchBody = 64 * 1024
const maxImageTextLength = 255
const maxImageTags = app.MaxImageTags

var errImagePatch = errors.New(
	"expected one supported image replace operation or one custom property add, replace, or remove")
var errImageName = errors.New("the image name must be a string of up to 255 characters")
var errImageTags = errors.New("image tags must be an array of strings of up to 255 characters each")
var errImageTagLimit = errors.New("the image tag count exceeds the limit of 128")

func (h handler) updateImage(w http.ResponseWriter, r *http.Request, projectID string) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != imagePatchType {
		w.Header().Set("Accept-Patch", imagePatchType)
		writeError(w, r, "Image PATCH requires "+imagePatchType+".", http.StatusUnsupportedMediaType)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImagePatchBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image patch is too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image patch.", http.StatusBadRequest)
		return
	}
	changes, err := parseImagePatch(data)
	var permission *imagePatchPermissionError
	if errors.As(err, &permission) {
		writeError(w, r, err.Error(), http.StatusForbidden)
		return
	}
	if errors.Is(err, errImageTagLimit) {
		writeError(w, r, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	image, err := h.service.Update(projectID, pathParam(r, "imageID"), changes)
	var propertyMissing *app.PropertyNotFoundError
	var propertyQuota *app.PropertyQuotaError
	switch {
	case errors.As(err, &propertyMissing):
		writeError(w, r, err.Error(), http.StatusConflict)
	case errors.As(err, &propertyQuota):
		writeError(w, r, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		writeError(w, r, "You are not authorized to complete modify_image action.", http.StatusForbidden)
	case errors.Is(err, app.ErrContainerFormatImmutable):
		writeError(w, r, "Attribute container_format can be only replaced for a queued image.", http.StatusForbidden)
	case errors.Is(err, app.ErrDiskFormatImmutable):
		writeError(w, r, "Attribute disk_format can be only replaced for a queued image.", http.StatusForbidden)
	case errors.Is(err, app.ErrImagePublicize):
		writeError(w, r, "The project member cannot make an image public.", http.StatusForbidden)
	case err != nil:
		writeError(w, r, "Unable to update image.", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, describeImage(image))
	}
}

func parseImagePatch(data []byte) (app.ImageUpdate, error) {
	var operations []json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &operations) != nil || len(operations) != 1 {
		return app.ImageUpdate{}, errImagePatch
	}
	fields, err := readPatchOperation(operations[0])
	if err != nil {
		return app.ImageUpdate{}, err
	}
	var op, path string
	if json.Unmarshal(fields["op"], &op) != nil ||
		json.Unmarshal(fields["path"], &path) != nil {
		return app.ImageUpdate{}, errImagePatch
	}
	switch op {
	case "add", "replace":
		if len(fields) != 3 || fields["value"] == nil {
			return app.ImageUpdate{}, errImagePatch
		}
	case "remove":
		if len(fields) != 2 {
			return app.ImageUpdate{}, errImagePatch
		}
	default:
		return app.ImageUpdate{}, errImagePatch
	}
	if op != "replace" {
		return parseImagePropertyPatch(op, path, fields["value"])
	}
	switch path {
	case "/container_format", "/disk_format":
		format, err := parseImageFormatUpdate(fields["value"], path[1:])
		if path == "/container_format" {
			return app.ImageUpdate{ContainerFormat: format}, err
		}
		return app.ImageUpdate{DiskFormat: format}, err
	case "/min_disk", "/min_ram":
		minimum, err := parseImageMinimumUpdate(fields["value"], path[1:])
		if path == "/min_disk" {
			return app.ImageUpdate{MinDiskGiB: minimum}, err
		}
		return app.ImageUpdate{MinRAMMiB: minimum}, err
	case "/name":
		var name *string
		if json.Unmarshal(fields["value"], &name) != nil || name == nil || utf8.RuneCountInString(*name) > maxImageTextLength {
			return app.ImageUpdate{}, errImageName
		}
		return app.ImageUpdate{Name: name}, nil
	case "/tags":
		tags, err := parseImageTags(fields["value"])
		return app.ImageUpdate{Tags: tags}, err
	case "/protected":
		protected, err := parseImageBoolean(fields["value"], "protected")
		return app.ImageUpdate{Protected: protected}, err
	case "/os_hidden":
		hidden, err := parseImageBoolean(fields["value"], "os_hidden")
		return app.ImageUpdate{Hidden: hidden}, err
	case "/visibility":
		var visibility *string
		if json.Unmarshal(fields["value"], &visibility) != nil || visibility == nil || !imageVisibilities[*visibility] {
			return app.ImageUpdate{}, errImageVisibility
		}
		return app.ImageUpdate{Visibility: visibility}, nil
	default:
		return parseImagePropertyPatch(op, path, fields["value"])
	}
}

func parseImageBoolean(raw json.RawMessage, field string) (*bool, error) {
	var value *bool
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, errors.New("the " + field + " value must be a boolean")
	}
	return value, nil
}

func readPatchOperation(data json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errImagePatch
	}
	fields := make(map[string]json.RawMessage, 3)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, errImagePatch
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, errImagePatch
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, errImagePatch
		}
		fields[key] = value
	}
	return fields, nil
}

func parseImageTags(data json.RawMessage) ([]string, error) {
	var entries []*string
	if json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, errImageTags
	}
	tags := make([]string, len(entries))
	for i, entry := range entries {
		if entry == nil || utf8.RuneCountInString(*entry) > maxImageTextLength {
			return nil, errImageTags
		}
		tags[i] = *entry
	}
	if len(tags) > maxImageTags {
		return nil, errImageTagLimit
	}
	return tags, nil
}
