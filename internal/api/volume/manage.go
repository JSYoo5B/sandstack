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

	serviceUnavailableMessage = "Service is unavailable at this time."
)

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
	if !checkRequestSchema(w, body, schema) || !versionAllows(w, r, 3, minimum) ||
		!h.authorize(w, r, projectID, "volume_extension:volume_manage") {
		return
	}
	var request struct {
		Volume manageVolumeFields `json:"volume"`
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
		if h.manageOnService(w, volume.Host, volume.Cluster) {
			h.acceptManagedVolume(w, r, projectID, sourceName, volume)
		}
	}
}

type manageVolumeFields struct {
	Host        string            `json:"host"`
	Cluster     string            `json:"cluster"`
	VolumeType  string            `json:"volume_type"`
	Ref         json.RawMessage   `json:"ref"`
	Name        *string           `json:"name"`
	Description *string           `json:"description"`
	Metadata    map[string]string `json:"metadata"`
	Bootable    json.RawMessage   `json:"bootable"`
	Zone        *string           `json:"availability_zone"`
}

func (h handler) acceptManagedVolume(
	w http.ResponseWriter, r *http.Request, projectID, sourceName string, fields manageVolumeFields,
) {
	bootable := false
	if fields.Bootable != nil {
		var ok bool
		if bootable, ok = parseCinderBoolean(fields.Bootable); !ok {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
	}
	trimmed := func(text *string) string {
		if text == nil {
			return ""
		}
		return strings.TrimSpace(*text)
	}
	var zone domain.NullableText
	if fields.Zone != nil {
		zone = domain.NullableText{Value: *fields.Zone, Valid: true}
	}
	volume, err := h.service.ManageExistingVolume(app.ManageVolume{
		ProjectID: projectID, UserID: credentialsOf(r).UserID, VolumeType: fields.VolumeType,
		Name: trimmed(fields.Name), Description: trimmed(fields.Description),
		Metadata: fields.Metadata, Bootable: bootable, SourceName: sourceName, Zone: zone,
	})
	switch {
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"volume": h.describeManagedVolume(r, volume)})
	}
}

func (h handler) describeManagedVolume(r *http.Request, volume domain.Volume) map[string]any {
	body := h.describeVolume(r, volume)
	view := map[string]any{
		"id": body.ID, "status": body.Status, "size": body.Size, "availability_zone": body.AvailabilityZone,
		"created_at": body.CreatedAt, "updated_at": body.UpdatedAt, "name": body.Name,
		"description": body.Description, "volume_type": body.VolumeType, "snapshot_id": body.SnapshotID,
		"source_volid": body.SourceVolumeID, "metadata": body.Metadata, "links": body.Links,
		"user_id": body.UserID, "bootable": body.Bootable, "encrypted": body.Encrypted,
		"replication_status": body.ReplicationStatus, "consistencygroup_id": body.ConsistencyGroupID,
		"multiattach": body.Multiattach, "attachments": body.Attachments,
	}
	if h.isAdmin(r) {
		view["migration_status"] = nil
	}
	return view
}

func (h handler) manageOnService(w http.ResponseWriter, host, cluster string) bool {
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
		return true
	}
	return false
}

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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L708-L724
func snapshotSourceName(ref json.RawMessage) string {
	var name string
	if json.Unmarshal(ref, &name) == nil {
		return name
	}
	name, _ = manageSourceName(ref)
	return name
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_manage.py#L44-L107
func (h handler) manageSnapshot(w http.ResponseWriter, r *http.Request, projectID string, minimum int) {
	body, ok := readSchemaBody(w, r)
	if !ok || !checkRequestSchema(w, body, manageSnapshotSchema) || !versionAllows(w, r, 3, minimum) {
		return
	}
	var request struct {
		Snapshot manageSnapshotFields `json:"snapshot"`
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
	if h.authorizeVolume(w, r, owner, volumeID, volumeGetPolicy, "snapshot_extension:snapshot_manage") {
		h.manageSnapshotOfVolume(w, r, projectID, volume, request.Snapshot)
	}
}

type manageSnapshotFields struct {
	VolumeID    string            `json:"volume_id"`
	Name        *string           `json:"name"`
	Description *string           `json:"description"`
	Metadata    map[string]string `json:"metadata"`
	Ref         json.RawMessage   `json:"ref"`
}

func (h handler) manageSnapshotOfVolume(
	w http.ResponseWriter, r *http.Request, projectID string, volume domain.Volume, fields manageSnapshotFields,
) {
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
		h.acceptManagedSnapshot(w, r, projectID, volume.ID, fields)
		return
	}
	writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+refused)
}

func (h handler) acceptManagedSnapshot(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, fields manageSnapshotFields,
) {
	nullable := func(text *string) domain.NullableText {
		if text == nil {
			return domain.NullableText{}
		}
		return domain.NullableText{Value: *text, Valid: true}
	}
	snapshot, err := h.service.ManageExistingSnapshot(volumeID, app.ManageSnapshot{
		ProjectID: projectID, UserID: credentialsOf(r).UserID, Name: nullable(fields.Name),
		Description: nullable(fields.Description), Metadata: fields.Metadata,
		SourceName: snapshotSourceName(fields.Ref),
	})
	switch {
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"snapshot": describeSnapshot(snapshot)})
	}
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
