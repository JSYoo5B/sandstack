package compute

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

func (h handler) rescueServer(w http.ResponseWriter, r *http.Request, scope requestScope, raw json.RawMessage) {
	spec, err := parseRescue(raw)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-rescue")
	if !allowed {
		return
	}
	spec.AllowVolumeBacked = scope.version.atLeast(87)
	password, err := h.servers.Rescue(scope.actionRequest(), pathParam(r, "serverID"), spec)
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var rescueErr *appcompute.RescueError
	var volumeErr *appcompute.RescueVolumeError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr), errors.As(err, &volumeErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &rescueErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to rescue the server.")
	default:
		writeJSON(w, http.StatusOK, struct {
			AdminPass string `json:"adminPass"`
		}{AdminPass: password})
	}
}

func (h handler) unrescueServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-unrescue")
	if !allowed {
		return
	}
	err := h.service.Unrescue(scope.actionRequest(), pathParam(r, "serverID"))
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to unrescue the server.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}

func parseRescue(raw json.RawMessage) (appcompute.ServerRescue, error) {
	var spec appcompute.ServerRescue
	if string(bytes.TrimSpace(raw)) == "null" {
		return spec, nil
	}
	fields, err := readUniqueObject(raw)
	if err != nil {
		return spec, errors.New("Invalid input for field 'rescue'.")
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		value := fields[key]
		switch key {
		case "adminPass":
			if json.Unmarshal(value, &spec.AdminPass) != nil || spec.AdminPass == nil {
				return spec, errors.New("Invalid input for field 'adminPass'.")
			}
		case "rescue_image_ref":
			if json.Unmarshal(value, &spec.ImageID) != nil || string(value) == "null" || !isUUIDLike(spec.ImageID) {
				return spec, errors.New("Invalid input for field 'rescue_image_ref'.")
			}
		default:
			return spec, errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}
	return spec, nil
}
