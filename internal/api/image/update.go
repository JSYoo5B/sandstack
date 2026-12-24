package image

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const maxImageTextLength = 255

var errImageOwner = errors.New("the image owner must be null or a string of up to 255 characters")

const (
	accessDenied  = "Access was denied to this resource."
	patchConflict = "There was a conflict when trying to complete your request."
)

func (h handler) updateImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (mediaType != imagePatchType && mediaType != legacyImagePatchType) {
		w.Header().Set("Accept-Patch", imagePatchTypes)
		writeUnsupportedMedia(w, r, mediaType, "Image PATCH expects Content-Type one of: "+imagePatchTypes)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageDocumentBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image patch is too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image patch.", http.StatusBadRequest)
		return
	}
	changes, err := parseImagePatch(data, mediaType)
	switch {
	case writeImagePatchRefusal(w, r, err):
		return
	case errors.Is(err, errImageServer):
		writeError(w, r, err.Error(), http.StatusInternalServerError)
		return
	case err != nil:
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}

	image, err := h.service.Update(caller, pathParam(r, "imageID"), changes...)
	var propertyMissing *app.PropertyNotFoundError
	var propertyPresent *app.PropertyPresentError
	var propertyQuota *app.PropertyQuotaError
	var encrypted *app.EncryptedImageError
	var tagQuota *app.TagLimitError
	var badValue *imagePatchValueError
	switch {
	case writePolicyError(w, r, err):
	case writeStoredValueError(w, r, err, ""):
	case writeImagePatchRefusal(w, r, err):
	case errors.Is(err, app.ErrOwnerUpdateForbidden), errors.As(err, &encrypted):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
	case errors.As(err, &propertyMissing), errors.As(err, &propertyPresent):
		writeErrorDetail(w, r, patchConflict, err.Error(), http.StatusConflict)
	case errors.As(err, &badValue):
		writeError(w, r, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errImageServer):
		writeError(w, r, err.Error(), http.StatusInternalServerError)
	case errors.As(err, &propertyQuota), errors.As(err, &tagQuota):
		writeError(w, r, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+pathParam(r, "imageID"), http.StatusNotFound)
	case errors.Is(err, app.ErrContainerFormatImmutable):
		writeError(w, r, "Attribute container_format can be only replaced for a queued image.", http.StatusForbidden)
	case errors.Is(err, app.ErrDiskFormatImmutable):
		writeError(w, r, "Attribute disk_format can be only replaced for a queued image.", http.StatusForbidden)
	case err != nil:
		writeError(w, r, "Unable to update image.", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, describeImage(image))
	}
}

func writeImagePatchRefusal(w http.ResponseWriter, r *http.Request, err error) bool {
	var permission *imagePatchPermissionError
	var forbidden *imagePatchForbiddenError
	var detail *imagePatchDetailError
	switch {
	case errors.As(err, &permission), errors.As(err, &forbidden):
		writeError(w, r, err.Error(), http.StatusForbidden)
	case errors.As(err, &detail) && detail.conflict:
		writeErrorDetail(w, r, patchConflict, err.Error(), http.StatusConflict)
	case errors.As(err, &detail):
		writeErrorDetail(w, r, accessDenied, err.Error(), http.StatusForbidden)
	default:
		return false
	}
	return true
}

func parseImageOwner(raw json.RawMessage) (*app.Owner, error) {
	var value *string
	if json.Unmarshal(raw, &value) != nil {
		return nil, errImageOwner
	}
	if value == nil {
		return &app.Owner{Null: true}, nil
	}
	if utf8.RuneCountInString(*value) > maxImageTextLength {
		return nil, errImageOwner
	}
	return &app.Owner{ProjectID: *value}, nil
}

func parseImageBoolean(raw json.RawMessage, field string) (*bool, error) {
	var value *bool
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, errors.New("the " + field + " value must be a boolean")
	}
	return value, nil
}
