package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

var errInvalidRebuild = errors.New(
	"Invalid input for rebuild: expected an imageRef and optional name, adminPass, metadata, and OS-DCF:diskConfig.")

var unsupportedRebuildFields = []string{"preserve_ephemeral", "accessIPv4", "accessIPv6", "personality"}

var supportedRebuildFields = []string{"imageRef", "name", "adminPass", "metadata", diskConfigField}

type rebuiltServerBody struct {
	serverCore
	AdminPass string `json:"adminPass"`
}

func (h handler) rebuildServer(w http.ResponseWriter, r *http.Request, scope requestScope, raw json.RawMessage) {
	spec, err := parseRebuild(raw, scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:rebuild")
	if !allowed {
		return
	}
	rebuilt, err := h.servers.Rebuild(scope.actionRequest(), pathParam(r, "serverID"), spec)
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var rebuildErr *appcompute.RebuildError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerMetadataQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &rebuildErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to rebuild the server.")
	default:
		progress := 0
		body := rebuiltServerBody{
			serverCore: h.serverCore(r, rebuilt.Server, scope.pathProject, h.serverView(scope, rebuilt.Server.ProjectID)),
			AdminPass:  rebuilt.AdminPass,
		}
		body.Progress = &progress
		body.Status = "REBUILD"
		w.Header().Set("Location", body.Links[0].Href)
		writeJSON(w, http.StatusAccepted, serverResponse{
			Server: versionedView(body, mutationFields(rebuilt.Server, scope.version)),
		})
	}
}

func parseRebuild(raw json.RawMessage, version microversion) (appcompute.ServerRebuild, error) {
	fields, err := readUniqueObject(raw)
	if err != nil {
		return appcompute.ServerRebuild{}, errInvalidRebuild
	}
	for key := range fields {
		if slices.Contains(unsupportedRebuildFields, key) {
			return appcompute.ServerRebuild{}, errors.New("The rebuild field '" + key + "' is not supported.")
		}
		if !slices.Contains(supportedRebuildFields, key) && (key != "description" || !version.atLeast(19)) {
			return appcompute.ServerRebuild{}, errors.New(
				"Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}

	var spec appcompute.ServerRebuild
	value, ok := fields["imageRef"]
	if !ok {
		return appcompute.ServerRebuild{}, errors.New("'imageRef' is a required property.")
	}
	if json.Unmarshal(value, &spec.ImageID) != nil || !isUUIDLike(spec.ImageID) {
		return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'imageRef'.")
	}
	if value, ok := fields["name"]; ok {
		var name string
		if json.Unmarshal(value, &name) != nil || !validServerName(name) {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'name'.")
		}
		spec.Name = &name
	}
	if value, ok := fields["description"]; ok {
		description, valid := parseDescription(value)
		if !valid {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'description'.")
		}
		spec.SetDescription, spec.Description = true, description
	}
	if value, ok := fields["adminPass"]; ok {
		if json.Unmarshal(value, &spec.AdminPass) != nil || spec.AdminPass == nil {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'adminPass'.")
		}
	}
	if value, ok := fields["metadata"]; ok {
		if spec.Metadata, err = parseMetadataObject(value); err != nil {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'metadata'.")
		}
	}
	if value, ok := fields[diskConfigField]; ok {
		var diskConfig string
		if json.Unmarshal(value, &diskConfig) != nil || (diskConfig != "AUTO" && diskConfig != "MANUAL") {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field '" + diskConfigField + "'.")
		}
		auto := diskConfig == "AUTO"
		spec.AutoDiskConfig = &auto
	}
	return spec, nil
}
