package volume

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	maxJSONBody                 = 112 * 1024
	volumeDeleteConflictMessage = "Invalid volume: Volume status must be available or error or error_restoring or " +
		"error_extending or error_managing and must not be migrating, attached, belong to a group, have snapshots, " +
		"awaiting a transfer, or be disassociated from snapshots after volume transfer."
)

// writeBodyTooLarge answers a body whose length the client did not declare. The
// size limit filter raises its own exception, outside Cinder's faults.
// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/sizelimit.py#L67-L78
func writeBodyTooLarge(w http.ResponseWriter, r *http.Request) {
	webob.Write(w, r, http.StatusRequestEntityTooLarge, "Request is too large. Larger than 114688.", "")
}

func readJSONBody(w http.ResponseWriter, r *http.Request, resource string) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeBodyTooLarge(w, r)
			return nil, false
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Unable to read the "+resource+" request.")
		return nil, false
	}
	return typedBody(w, r, data)
}

// typedBody returns nil for an empty body or one without a Content-Type, which
// Cinder passes on as no body at all.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L722-L734
func typedBody(w http.ResponseWriter, r *http.Request, data []byte) ([]byte, bool) {
	contentTypes, typed := r.Header["Content-Type"]
	if len(data) == 0 || !typed {
		return nil, true
	}
	mediaType, _, err := mime.ParseMediaType(strings.Join(contentTypes, ","))
	if err != nil || (mediaType != "application/json" && mediaType != "application/vnd.openstack.volume+json") {
		writeFault(w, http.StatusUnsupportedMediaType, "badMediaType", "Unsupported Content-Type")
		return nil, false
	}
	return data, true
}

// requireBody answers a missing body as Cinder does. Its schema decorator reads
// the body argument before any controller code runs, and fails without one.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/__init__.py#L42-L60
func requireBody(w http.ResponseWriter, body []byte) bool {
	if body == nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return false
	}
	return true
}

func (h handler) createVolume(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "volume")
	if !ok {
		return
	}
	schema := volumeCreateSchema
	switch version := volumeVersion(r); {
	case version.AtLeast(3, 53):
		schema = volumeCreateV353Schema
	case version.AtLeast(3, 47):
		schema = volumeCreateV347Schema
	case version.AtLeast(3, 13):
		schema = volumeCreateV313Schema
	}
	if !checkRequestSchema(w, data, schema) || !checkRequestSchema(w, data, schedulerHintsSchema) {
		return
	}
	params, err := parseCreateVolume(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	userID, ok := h.requestUser(w, r)
	if !ok {
		return
	}
	volume, err := h.service.CreateVolume(projectID, userID, app.CreateRequest{
		VolumeType:       params.volumeType,
		ImageID:          params.imageID,
		EmptyImageID:     params.emptyImageID,
		SnapshotID:       params.snapshotID,
		SourceVolumeID:   params.sourceVolumeID,
		BackupID:         params.backupID,
		RequestID:        w.Header().Get("X-Openstack-Request-Id"),
		Name:             params.name,
		Description:      params.description,
		EmptyName:        params.named && params.name == "",
		EmptyDescription: params.described && params.description == "",
		Size:             params.size,
		Metadata:         params.metadata,
		GroupID:          params.groupID,
		GroupIDList:      params.groupIDList,
		ConsistencyID:    params.consistencyID,
		BackupIDList:     params.backupIDList,
		Admin:            h.isAdmin(r),
		ImageSnapshots:   volumeVersion(r).AtLeast(3, 46),
		AvailabilityZone: params.zone,
		Multiattach:      params.multiattach,
		Authorize:        h.volumeCreateAuthorizer(r, projectID, params),
		AuthorizeMultiattach: func() error {
			return h.authorizeAll(r, projectID, volumeMultiattachPolicy)
		},
	})
	var refusal app.PolicyError
	var imageSource app.VolumeSourceImageError
	var imageSnapshot app.ImageSnapshotNotFoundError
	var backupSize app.VolumeSmallerThanBackupError
	var mismatch app.SourceTypeMismatchError
	var hiddenType app.HiddenVolumeTypeError
	var imageType app.ImageVolumeTypeNotFoundError
	var groupRefusal app.GroupRefusalError
	var missingGroup app.MissingGroupError
	var ambiguousImage app.AmbiguousImageNameError
	var virtualSize app.ReimageImageError
	var unknownZone app.UnknownVolumeZoneError
	var typeZones app.TypeAvailabilityZonesError
	switch {
	case errors.As(err, &ambiguousImage):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &virtualSize), errors.As(err, &unknownZone), errors.As(err, &typeZones),
		errors.Is(err, app.ErrMultiattachRemoved):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, &refusal):
		writePolicyRefusal(w, refusal.Action)
	case errors.Is(err, app.ErrGroupNotProceedable), errors.As(err, &groupRefusal):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrResourceIDList):
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	case errors.As(err, &missingGroup):
		writeGroupNotFound(w, missingGroup.ID)
	case errors.As(err, &hiddenType):
		writeVolumeTypeIDNotFound(w, hiddenType.ID)
	case errors.As(err, &imageType):
		writeVolumeTypeNotFound(w, imageType.Selector)
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeNotFound(w, params.volumeType)
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, params.snapshotID)
	case errors.Is(err, app.ErrVolumeSourceNotFound):
		writeVolumeNotFound(w, params.sourceVolumeID)
	case errors.Is(err, app.ErrBackupNotFound):
		writeBackupNotFound(w, params.backupID)
	case errors.As(err, &imageSnapshot):
		writeFault(w, http.StatusNotFound, "itemNotFound", imageSnapshot.Error())
	case errors.Is(err, app.ErrVolumeSizeRequired):
		writeFault(w, http.StatusBadRequest, "badRequest", errVolumeRequestNotComplied.Error())
	case errors.Is(err, app.ErrVolumeSourceBackupState), errors.As(err, &backupSize):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrMultipleVolumeSources):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid input received: May specify only one of backup, imageRef, snapshot, source volume")
	case errors.Is(err, app.ErrSnapshotStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid snapshot: Originating snapshot status must be one of 'available' values")
	case errors.As(err, &imageSource):
		writeFault(w, http.StatusBadRequest, "badRequest", imageSource.Error())
	case errors.Is(err, app.ErrVolumeSourceImageUnavailable):
		writeFault(w, http.StatusBadRequest, "badRequest", errInvalidImageReference.Error())
	case errors.Is(err, app.ErrVolumeSourceState), errors.Is(err, app.ErrVolumeSmallerThanSource):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrInvalidVolumeSize), errors.Is(err, app.ErrVolumeSmallerThanSnapshot):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, &mismatch), errors.Is(err, app.ErrEncryptedMultiattach),
		errors.Is(err, app.ErrInvalidEncryptionSpec):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case writeTypeSizeFault(w, err):
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the volume.")
	default:
		writeJSON(w, http.StatusAccepted, volumeResponse{Volume: h.describeVolume(r, volume)})
	}
}

func (h handler) deleteVolume(w http.ResponseWriter, r *http.Request, projectID string, cascade bool) {
	var firstByte [1]byte
	if _, err := io.ReadFull(r.Body, firstByte[:]); err != io.EOF {
		writeFault(w, http.StatusBadRequest, "badRequest", "Volume deletion requires an empty request body.")
		return
	}

	if !h.guardVolume(w, r, projectID, pathParam(r, "volumeID"), volumeGetPolicy, volumeDeletePolicy) {
		return
	}
	deleteVolume := h.service.Delete
	if cascade {
		admin := h.isAdmin(r)
		deleteVolume = func(projectID, volumeID string) error {
			return h.service.DeleteCascade(projectID, volumeID, admin)
		}
	}
	err := deleteVolume(projectID, pathParam(r, "volumeID"))
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, pathParam(r, "volumeID"))
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrVolumeHasSnapshots), errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", volumeDeleteConflictMessage)
	case errors.Is(err, app.ErrCascadeSnapshotUpdate):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the volume.")
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}
