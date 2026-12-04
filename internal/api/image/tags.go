package image

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (h handler) addTag(w http.ResponseWriter, r *http.Request, projectID string) {
	imageID, tag, ok := imageTagParams(w, r)
	if !ok {
		return
	}
	if utf8.RuneCountInString(tag) > maxImageTextLength {
		writeError(w, r, tagTooLongMessage(tag), http.StatusBadRequest)
		return
	}
	err := h.service.AddTag(projectID, imageID, tag)
	var limit *app.TagLimitError
	switch {
	case err == nil:
		writeNoContent(w)
	case errors.As(err, &limit):
		writeError(w, r, "Image tag limit exceeded for image "+imageID+": "+limit.Error()+":",
			http.StatusRequestEntityTooLarge)
	default:
		writeImageTagError(w, r, imageID, err)
	}
}

func (h handler) removeTag(w http.ResponseWriter, r *http.Request, projectID string) {
	imageID, tag, ok := imageTagParams(w, r)
	if !ok {
		return
	}
	err := h.service.RemoveTag(projectID, imageID, tag)
	switch {
	case err == nil:
		writeNoContent(w)
	case errors.Is(err, app.ErrImageTagNotFound):
		writeError(w, r, "The resource could not be found.", http.StatusNotFound)
	default:
		writeImageTagError(w, r, imageID, err)
	}
}

func imageTagParams(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	imageID, tag := chi.URLParam(r, "imageID"), chi.URLParam(r, "tag")
	if r.URL.RawPath == "" {
		return imageID, tag, true
	}
	var err error
	if tag, err = url.PathUnescape(tag); err == nil {
		imageID, err = url.PathUnescape(imageID)
	}
	if err != nil {
		writeError(w, r, "The image tag path is not valid.", http.StatusBadRequest)
		return "", "", false
	}
	return imageID, tag, true
}

func tagTooLongMessage(tag string) string {
	repr := pythonStringRepr(tag)
	instance := strings.ReplaceAll(pythonPrettyString(tag), "\n", "\n    ")
	return "Provided object does not match schema 'image': " + repr + " is too long\n\n" +
		"Failed validating 'maxLength' in schema['properties']['tags']['items']:\n" +
		"    {'type': 'string', 'maxLength': 255}\n\n" +
		"On instance['tags'][0]:\n" +
		"    " + instance
}

func writeImageTagError(w http.ResponseWriter, r *http.Request, imageID string, err error) {
	switch {
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image "+imageID+" not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrImageForbidden):
		writeError(w, r, "You are not authorized to complete modify_image action.", http.StatusForbidden)
	default:
		writeError(w, r, "Unable to update image tags.", http.StatusInternalServerError)
	}
}
