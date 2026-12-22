package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const imageCatalogPath = "/image"

var errInvalidCreateImage = errors.New("Invalid input for createImage: expected a name and optional metadata.")

func (h handler) createServerImage(w http.ResponseWriter, r *http.Request, scope requestScope, raw json.RawMessage) {
	name, metadata, err := parseCreateImage(raw)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:create_image")
	if !allowed {
		return
	}
	createImage := h.servers.CreateImage
	if scope.version.atLeast(39) {
		createImage = h.servers.CreateImageUnlimited
	}
	imageID, err := createImage(scope.actionRequest(), pathParam(r, "serverID"), name, metadata)
	var stateErr *appcompute.InvalidStateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrImageMetadataQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appvolume.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+err.Error()+
			" (HTTP 400) (Request-ID: "+w.Header().Get("X-Openstack-Request-Id")+")")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the server image.")
	case scope.version.atLeast(45):
		writeJSON(w, http.StatusAccepted, struct {
			ImageID string `json:"image_id"`
		}{imageID})
	default:
		w.Header().Set("Location", h.endpointURL(r, imageCatalogPath+"/images/"+url.PathEscape(imageID)))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusAccepted)
	}
}

func parseCreateImage(raw json.RawMessage) (string, map[string]string, error) {
	fields, err := readUniqueObject(raw)
	if err != nil {
		return "", nil, errInvalidCreateImage
	}
	for key := range fields {
		if key != "name" && key != "metadata" {
			return "", nil, errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}
	var name string
	if json.Unmarshal(fields["name"], &name) != nil || !validServerName(name) {
		return "", nil, errInvalidCreateImage
	}
	var metadata map[string]string
	if value, ok := fields["metadata"]; ok {
		if metadata, err = parseMetadataObject(value); err != nil {
			return "", nil, errInvalidCreateImage
		}
	}
	return name, metadata, nil
}
