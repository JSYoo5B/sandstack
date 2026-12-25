package compute

import (
	"errors"
	"net/http"
	"net/url"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const imageCatalogPath = "/image"

func (h handler) createServerImage(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, createImageSchema())
	if !ok {
		return
	}
	request := body.fields["createImage"]
	name := pythontext.TrimSpace(request.fields["name"].text)
	var metadata map[string]string
	if value, ok := request.field("metadata"); ok {
		metadata = stringFields(value)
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
	var sourceErr appvolume.SnapshotSourceStateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrImageMetadataQuota), errors.Is(err, appcompute.ErrSnapshotQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrGuestAgentDisabled):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(pathParam(r, "serverID"), "createImage"))
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appvolume.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+err.Error()+
			" (HTTP 400) (Request-ID: "+w.Header().Get("X-Openstack-Request-Id")+")")
	case errors.As(err, &sourceErr):
		reason := sourceErr.Refusal
		if reason == "" {
			reason = "Volume " + sourceErr.VolumeID + " status must be available, in-use, but current status is: " +
				string(sourceErr.State) + "."
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: Invalid volume: "+reason+
			" (HTTP 400) (Request-ID: "+w.Header().Get("X-Openstack-Request-Id")+")")
	case errors.Is(err, appvolume.ErrVolumeNotFound), errors.As(err, new(appvolume.HiddenVolumeTypeError)):
		writeUnexpectedFault(w, "nova.exception.VolumeNotFound")
	case writeImageCreateBadRequest(w, err), writeImageCreateFault(w, err):
	case writeImageFieldFault(w, err):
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

func stringFields(value pyValue) map[string]string {
	values := make(map[string]string, len(value.keys))
	for _, key := range value.keys {
		values[key] = value.fields[key].text
	}
	return values
}
