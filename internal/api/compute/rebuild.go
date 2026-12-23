package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

var errInvalidRebuild = errors.New(
	"Invalid input for rebuild: expected an imageRef and optional name, adminPass, metadata, and OS-DCF:diskConfig.")

var unsupportedRebuildFields = []string{"preserve_ephemeral"}

var supportedRebuildFields = []string{"imageRef", "name", "adminPass", "metadata", diskConfigField,
	accessIPv4Field, accessIPv6Field,
}

const (
	rebuildKeyPairMicroversion    = 54
	reimageBootVolumeMicroversion = 93
)

func versionedRebuildField(key string, version microversion) bool {
	switch key {
	case "description":
		return version.atLeast(19)
	case "hostname":
		return version.atLeast(hostnameMicroversion)
	case "key_name":
		return version.atLeast(rebuildKeyPairMicroversion)
	case personalityField:
		return !version.atLeast(personalityMicroversion)
	case "user_data":
		return version.atLeast(personalityMicroversion)
	case trustedCertsField:
		return version.atLeast(trustedCertsMicroversion)
	}
	return false
}

func validKeyNameOrNone(name string) bool {
	length := utf8.RuneCountInString(name)
	return length >= 1 && length <= 255
}

func rebuildFields(server appcompute.ServerDetail, view serverView) []viewField {
	version := view.version
	fields := mutationFields(server, view)
	if version.atLeast(rebuildKeyPairMicroversion) {
		var keyName *string
		if server.KeyName != "" {
			keyName = &server.KeyName
		}
		fields = append(fields, viewField{key: "key_name", value: keyName})
	}
	if version.atLeast(personalityMicroversion) {
		fields = append(fields, viewField{key: "user_data", value: server.UserData})
	}
	return fields
}

type rebuiltServerBody struct {
	serverCore
	AdminPass string `json:"adminPass"`
}

func (h handler) rebuildServer(w http.ResponseWriter, r *http.Request, scope requestScope, raw json.RawMessage) {
	spec, err := parseRebuild(raw, scope.version)
	if errors.Is(err, errIncompletePersonality) {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to rebuild the server.")
		return
	}
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:rebuild")
	if !allowed {
		return
	}
	if owner, found := h.service.Owner(pathParam(r, "serverID")); spec.SetTrustedCerts && found &&
		owner.ProjectID == scope.projectID {
		target := policy.Target{"project_id": owner.ProjectID, "user_id": owner.UserID}
		if !h.authorize(w, scope, "os_compute_api:servers:rebuild:trusted_certs", target) {
			return
		}
	}
	spec.ReimageBootVolume = scope.version.atLeast(reimageBootVolumeMicroversion)
	rebuilt, err := h.servers.Rebuild(scope.actionRequest(), pathParam(r, "serverID"), spec)
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var rebuildErr *appcompute.RebuildError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrForbiddenWithShare):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerMetadataQuota), errors.Is(err, appcompute.ErrPersonalityQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrKeyPairNotFound):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid key_name provided.")
	case errors.As(err, &rebuildErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to rebuild the server.")
	case scope.version.atLeast(apiCleanupVersion):
		view := h.fullView(scope, rebuilt.Server.ProjectID)
		view.rebuilding = true
		server := h.detailedServer(r, rebuilt.Server, scope.pathProject, view,
			viewField{key: "adminPass", value: rebuilt.AdminPass},
			viewField{key: "user_data", value: rebuilt.Server.UserData})
		w.Header().Set("Location", h.serverLinks(r, rebuilt.Server.ID, computeProjectPath(scope.pathProject))[0].Href)
		writeJSON(w, http.StatusAccepted, serverResponse{Server: server})
	default:
		progress := 0
		view := h.memberView(scope, rebuilt.Server.ProjectID)
		body := rebuiltServerBody{
			serverCore: h.serverCore(r, rebuilt.Server, scope.pathProject, view),
			AdminPass:  rebuilt.AdminPass,
		}
		body.Progress = &progress
		body.Status = "REBUILD"
		w.Header().Set("Location", body.Links[0].Href)
		writeJSON(w, http.StatusAccepted, serverResponse{
			Server: versionedView(body, rebuildFields(rebuilt.Server, view)),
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
		if !slices.Contains(supportedRebuildFields, key) && !versionedRebuildField(key, version) {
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
	if spec.AccessIPv4, spec.AccessIPv6, err = parseAccessIPs(fields); err != nil {
		return appcompute.ServerRebuild{}, err
	}
	if spec.InjectedFiles, err = parsePersonality(fields); err != nil {
		return appcompute.ServerRebuild{}, err
	}
	if value, ok := fields["hostname"]; ok {
		hostname, err := parseHostname(value, version)
		if err != nil {
			return appcompute.ServerRebuild{}, err
		}
		spec.Hostname = &hostname
	}
	if value, ok := fields["description"]; ok {
		description, valid := parseDescription(value)
		if !valid {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'description'.")
		}
		spec.SetDescription, spec.Description = true, description
	}
	if value, ok := fields["key_name"]; ok {
		var keyName *string
		if json.Unmarshal(value, &keyName) != nil || (keyName != nil && !validKeyNameOrNone(*keyName)) {
			return appcompute.ServerRebuild{}, errors.New("Invalid input for field 'key_name'.")
		}
		spec.SetKeyName = true
		if keyName != nil {
			spec.KeyName = *keyName
		}
	}
	if value, ok := fields["user_data"]; ok {
		if spec.UserData, err = checkUserData(value); err != nil {
			return appcompute.ServerRebuild{}, err
		}
		spec.SetUserData = true
	}
	if value, ok := fields[trustedCertsField]; ok {
		if spec.TrustedCerts, err = parseTrustedCerts(value); err != nil {
			return appcompute.ServerRebuild{}, err
		}
		spec.SetTrustedCerts = true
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
