package compute

import (
	"errors"
	"net/http"
	"net/netip"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	rebuildKeyPairMicroversion    = 54
	reimageBootVolumeMicroversion = 93
)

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

func (h handler) rebuildServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, rebuildSchema(scope.version))
	if !ok {
		return
	}
	spec, err := rebuildSpec(body.fields["rebuild"])
	incomplete := errors.Is(err, errIncompletePersonality)
	if err != nil && !incomplete {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:rebuild")
	if !allowed {
		return
	}
	if incomplete {
		writeUnexpectedFault(w, "KeyError")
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
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(pathParam(r, "serverID"), "rebuild"))
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerMetadataQuota), errors.Is(err, appcompute.ErrPersonalityQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrImageConfigDrive):
		writeUnexpectedFault(w, "nova.exception.InvalidImageConfigDrive")
	case errors.Is(err, appcompute.ErrRootVolumeUnmapped):
		writeUnexpectedFault(w, "nova.exception.NovaException")
	case errors.Is(err, appvolume.ErrVolumeNotFound):
		writeUnexpectedFault(w, "nova.exception.VolumeNotFound")
	case errors.Is(err, appcompute.ErrExtraSpecNumber):
		writeUnexpectedFault(w, "ValueError")
	case errors.Is(err, appcompute.ErrCPUSetExpression):
		writeUnexpectedFault(w, "nova.exception.Invalid")
	case writeGuestRefusal(w, err):
	case errors.Is(err, appcompute.ErrZeroDiskFlavor):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrKeyPairNotFound):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid key_name provided.")
	case errors.As(err, &rebuildErr), errors.As(err, new(*appcompute.CreateError)):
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

func rebuildSpec(request pyValue) (appcompute.ServerRebuild, error) {
	var spec appcompute.ServerRebuild
	if value, ok := request.field("preserve_ephemeral"); ok {
		spec.PreserveEphemeral = truthy(value)
	}
	text := func(name string) *string {
		value, ok := request.field(name)
		if !ok || value.kind != pyString {
			return nil
		}
		return &value.text
	}
	address := func(name string) *string {
		value := text(name)
		if value == nil {
			return nil
		}
		stored := netip.MustParseAddr(*value).String()
		return &stored
	}
	spec.ImageID = request.fields["imageRef"].text
	if name := text("name"); name != nil {
		normalized := pythontext.TrimSpace(*name)
		spec.Name = &normalized
	}
	spec.AdminPass = text("adminPass")
	spec.Hostname = text("hostname")
	spec.AccessIPv4, spec.AccessIPv6 = address(accessIPv4Field), address(accessIPv6Field)
	_, spec.SetDescription = request.field("description")
	spec.Description = text("description")
	_, spec.SetKeyName = request.field("key_name")
	spec.KeyName = request.fields["key_name"].text
	_, spec.SetUserData = request.field("user_data")
	spec.UserData = text("user_data")
	if value, ok := request.field(trustedCertsField); ok {
		spec.SetTrustedCerts = true
		for _, cert := range value.items {
			spec.TrustedCerts = append(spec.TrustedCerts, cert.text)
		}
	}
	if value, ok := request.field("metadata"); ok {
		spec.Metadata = stringFields(value)
	}
	spec.AutoDiskConfig = autoDiskConfigOf(request)
	if value, ok := request.field(personalityField); ok {
		spec.InjectedFiles = []appcompute.InjectedFile{}
		for _, item := range value.items {
			path, hasPath := item.field("path")
			contents, hasContents := item.field("contents")
			if !hasPath || !hasContents {
				return spec, errIncompletePersonality
			}
			spec.InjectedFiles = append(spec.InjectedFiles,
				appcompute.InjectedFile{Path: path.text, Contents: contents.text})
		}
	}
	return spec, nil
}
