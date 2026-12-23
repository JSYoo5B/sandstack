package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	volumeManagePath   = projectPath + "/os-volume-manage"
	snapshotManagePath = projectPath + "/os-snapshot-manage"

	manageUnsupportedMessage  = "The requested functionality is not supported."
	serviceUnavailableMessage = "Service is unavailable at this time."
)

// SandStack's backend holds nothing outside Block Storage, so a request that
// passes every check is answered as unsupported instead of accepted.
func writeManageUnsupported(w http.ResponseWriter) {
	writeFault(w, http.StatusNotImplemented, "notImplemented", manageUnsupportedMessage)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_manage.py#L46-L173
func (h handler) manageVolume(w http.ResponseWriter, r *http.Request, projectID string, minimum int) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	version := volumeVersion(r)
	schema := manageVolumeSchema
	if version.AtLeast(3, 16) {
		schema = manageClusterVolumeSchema
	}
	if !validateBody(w, body, schema) || !versionAllows(w, r, 3, minimum) ||
		!h.authorize(w, r, projectID, "volume_extension:volume_manage") {
		return
	}
	var request struct {
		Volume struct {
			Host       string          `json:"host"`
			Cluster    string          `json:"cluster"`
			VolumeType string          `json:"volume_type"`
			Ref        json.RawMessage `json:"ref"`
		} `json:"volume"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	volume := request.Volume
	missing := "Host field is missing."
	if version.AtLeast(3, 16) {
		missing = "One and only one of cluster and host must be set."
	}
	if (volume.Host == "") == (volume.Cluster == "") {
		writeInvalidInput(w, missing)
		return
	}
	sourceName, ok := manageSourceName(volume.Ref)
	err := h.service.CheckManageVolume(projectID, volume.VolumeType, sourceName)
	var unknownType app.ManageTypeNotFoundError
	switch {
	case errors.As(err, &unknownType):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume type: "+err.Error())
	case !ok:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	case errors.Is(err, app.ErrVolumeAlreadyManaged):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case errors.Is(err, app.ErrManagedTypeEncrypted):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume type: "+err.Error())
	default:
		h.manageOnService(w, volume.Host, volume.Cluster)
	}
}

func (h handler) manageOnService(w http.ResponseWriter, host, cluster string) {
	service, err := h.service.ManagedVolumeService(host, cluster)
	switch {
	case err != nil:
		kind, name := "Host", host
		if host == "" {
			kind, name = "Cluster", cluster
		}
		writeFault(w, http.StatusBadRequest, "badRequest", kind+" '"+name+"' not found")
	case service.Disabled:
		writeFault(w, http.StatusBadRequest, "badRequest", serviceUnavailableMessage)
	default:
		writeManageUnsupported(w)
	}
}

// manageSourceName reads ref's source-name as Cinder does. It reports false
// where Cinder fails on a value that is not a string.
func manageSourceName(ref json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(ref, &text) == nil {
		return "", !strings.Contains(text, "source-name")
	}
	var fields map[string]any
	if json.Unmarshal(ref, &fields) != nil {
		return "", false
	}
	value, present := fields["source-name"]
	if !present {
		return "", true
	}
	name, ok := value.(string)
	return name, ok
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_manage.py#L44-L107
func (h handler) manageSnapshot(w http.ResponseWriter, r *http.Request, projectID string, minimum int) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, manageSnapshotSchema) || !versionAllows(w, r, 3, minimum) {
		return
	}
	var request struct {
		Snapshot struct {
			VolumeID string `json:"volume_id"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	volumeID := request.Snapshot.VolumeID
	owner := projectID
	if project, found := h.service.VolumeProject(volumeID); found && h.isAdmin(r) {
		owner = project
	}
	volume, err := h.service.Lookup(owner, volumeID)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
		return
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	if h.authorize(w, r, owner, "snapshot_extension:snapshot_manage") {
		h.manageSnapshotOfVolume(w, volume)
	}
}

func (h handler) manageSnapshotOfVolume(w http.ResponseWriter, volume domain.Volume) {
	if volume.Unscheduled {
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Service "+app.VolumeServiceTopic+" could not be found.")
		return
	}
	service, err := h.service.ManagedVolumeService(app.VolumeServiceHost, "")
	refused := ""
	switch {
	case err != nil || service.Disabled:
		writeFault(w, http.StatusBadRequest, "badRequest", serviceUnavailableMessage)
		return
	case volume.State == domain.StateMaintenance:
		refused = "The snapshot cannot be created when the volume is in maintenance mode."
	case app.VolumeMigrating(volume):
		refused = "Snapshot cannot be created while volume is migrating."
	case volume.State == domain.StateError:
		refused = "The snapshot cannot be created when the volume is in error status."
	default:
		writeManageUnsupported(w)
		return
	}
	writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+refused)
}

func (h handler) manageVolumeAt(minimum int) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		h.manageVolume(w, r, projectID, minimum)
	}
}

func (h handler) manageSnapshotAt(minimum int) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		h.manageSnapshot(w, r, projectID, minimum)
	}
}
