package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

var (
	errInvalidUploadImageAction = errors.New(
		"expected os-volume_upload_image with an image_name of 1 to 255 characters " +
			"and an optional force, disk_format, and container_format",
	)
	errInvalidUploadImageParamsAction = errors.New(
		"expected os-volume_upload_image with an image_name of 1 to 255 characters " +
			"and an optional force, disk_format, container_format, visibility, and protected",
	)
	uploadDiskFormats  = []string{"raw", "vmdk", "vdi", "qcow2", "vhd", "vhdx", "ploop"}
	uploadVisibilities = []string{"community", "public", "private", "shared"}
)

type uploadImageResponse struct {
	UploadImage uploadImageBody `json:"os-volume_upload_image"`
}

type uploadImageBody struct {
	ID                 string               `json:"id"`
	UpdatedAt          *string              `json:"updated_at"`
	Status             string               `json:"status"`
	DisplayDescription *string              `json:"display_description"`
	Size               int                  `json:"size"`
	VolumeType         uploadVolumeTypeBody `json:"volume_type"`
	ImageID            string               `json:"image_id"`
	ContainerFormat    *string              `json:"container_format"`
	DiskFormat         string               `json:"disk_format"`
	ImageName          string               `json:"image_name"`
	Protected          bool                 `json:"protected"`
	Visibility         string               `json:"visibility"`
}

type uploadVolumeTypeBody struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description *string            `json:"description"`
	IsPublic    bool               `json:"is_public"`
	ExtraSpecs  map[string]*string `json:"extra_specs"`
	QOSSpecsID  *string            `json:"qos_specs_id"`
	CreatedAt   *string            `json:"created_at"`
	UpdatedAt   *string            `json:"updated_at"`
	Deleted     bool               `json:"deleted"`
	DeletedAt   *string            `json:"deleted_at"`
}

type uploadImageParams struct {
	request        app.UploadImageRequest
	invalidFormats bool
}

func parseUploadImage(version Version, data json.RawMessage) (uploadImageParams, error) {
	withParams := version.AtLeast(3, 1)
	errInvalid := errInvalidUploadImageAction
	if withParams {
		errInvalid = errInvalidUploadImageParamsAction
	}
	fields, err := readLastValueObject(data)
	if err != nil {
		return uploadImageParams{}, errInvalid
	}
	var name *string
	if json.Unmarshal(fields["image_name"], &name) != nil || name == nil ||
		*name == "" || utf8.RuneCountInString(*name) > maxVolumeTextLength {
		return uploadImageParams{}, errInvalid
	}
	params := uploadImageParams{request: app.UploadImageRequest{
		ImageName:       *name,
		ContainerFormat: "bare",
		DiskFormat:      "raw",
	}}
	if withParams {
		params.request.Visibility = "private"
	}
	for field, raw := range fields {
		switch field {
		case "image_name":
		case "force":
			force, ok := parseCinderBoolean(raw)
			if !ok {
				return uploadImageParams{}, errInvalid
			}
			params.request.Force = force
		case "disk_format":
			var format *string
			if json.Unmarshal(raw, &format) != nil || format == nil || !slices.Contains(uploadDiskFormats, *format) {
				return uploadImageParams{}, errInvalid
			}
			params.request.DiskFormat = *format
		case "container_format":
			var format *string
			if json.Unmarshal(raw, &format) != nil ||
				(format != nil && utf8.RuneCountInString(*format) > maxVolumeTextLength) {
				return uploadImageParams{}, errInvalid
			}
			params.request.ContainerFormat = ""
			if format != nil {
				params.request.ContainerFormat = *format
				params.invalidFormats = *format == ""
			}
		case "visibility":
			var visibility *string
			if !withParams || json.Unmarshal(raw, &visibility) != nil || visibility == nil ||
				!slices.Contains(uploadVisibilities, *visibility) {
				return uploadImageParams{}, errInvalid
			}
			params.request.Visibility = *visibility
		case "protected":
			protected, ok := parseCinderBoolean(raw)
			if !withParams || !ok {
				return uploadImageParams{}, errInvalid
			}
			params.request.Protected = protected
		default:
			return uploadImageParams{}, errInvalid
		}
	}
	return params, nil
}

func (h handler) uploadVolumeImage(
	w http.ResponseWriter, r *http.Request, version Version,
	requesterProjectID, projectID, volumeID string, data json.RawMessage,
) {
	params, err := parseUploadImage(version, data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeUploadImagePolicy) {
		return
	}
	if h.refusesEncryptedFormat(w, projectID, volumeID, params.request) {
		return
	}
	if params.request.Visibility == "public" && !h.authorize(w, r, projectID, volumeUploadPublicPolicy) {
		return
	}
	if params.invalidFormats {
		writeFault(w, http.StatusBadRequest, "badRequest", "The image service rejected the container_format.")
		return
	}
	params.request.RequestID = w.Header().Get("X-Openstack-Request-Id")
	params.request.ImageProjectID = requesterProjectID
	uploaded, err := h.service.UploadImage(projectID, volumeID, params.request)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid volume: Volume "+volumeID+" status must be available")
	case errors.Is(err, app.ErrUploadImageCompression), errors.Is(err, app.ErrUploadEncryptedFormat):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrUploadImageRejected):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to upload the volume to an image.")
	default:
		writeJSON(w, http.StatusAccepted, uploadImageResponse{UploadImage: describeUploadedImage(uploaded)})
	}
}

func describeUploadedImage(uploaded app.UploadedImage) uploadImageBody {
	volume, volumeType, image := uploaded.Volume, uploaded.VolumeType, uploaded.Image
	extraSpecs := make(map[string]*string, len(volumeType.ExtraSpecs))
	for key, value := range volumeType.ExtraSpecs {
		extraSpecs[key] = describeNullableText(value)
	}
	return uploadImageBody{
		ID:                 volume.ID,
		UpdatedAt:          optionalTimestamp(volume.UpdatedAt),
		Status:             "uploading",
		DisplayDescription: describeNullableText(volume.Description),
		Size:               volume.Size,
		VolumeType: uploadVolumeTypeBody{
			ID:          volumeType.ID,
			Name:        volumeType.Name,
			Description: volumeType.Description,
			IsPublic:    volumeType.Public,
			ExtraSpecs:  extraSpecs,
			QOSSpecsID:  optionalText(volumeType.QoSSpecsID),
			CreatedAt:   optionalTimestamp(volumeType.CreatedAt),
			UpdatedAt:   optionalTimestamp(volumeType.UpdatedAt),
		},
		ImageID:         image.ID,
		ContainerFormat: optionalText(image.ContainerFormat),
		DiskFormat:      image.DiskFormat,
		ImageName:       image.Name,
		Protected:       image.Protected,
		Visibility:      image.Visibility,
	}
}

func (h handler) refusesEncryptedFormat(
	w http.ResponseWriter, projectID, volumeID string, request app.UploadImageRequest,
) bool {
	volume, err := h.service.Lookup(projectID, volumeID)
	if err != nil || volume.EncryptionKeyID == "" ||
		request.DiskFormat == "raw" && request.ContainerFormat == "bare" {
		return false
	}
	writeFault(w, http.StatusBadRequest, "badRequest", app.ErrUploadEncryptedFormat.Error())
	return true
}
