package volume

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrUploadImageUnavailable = errors.New("the image service is not available for volume uploads")
	ErrUploadImageRejected    = errors.New("the image service rejected the volume image")
	ErrUploadImageCompression = errors.New("Image compression upload disallowed, but container_format is compressed")
)

const compressedContainerFormat = "compressed"

var (
	uploadImageCoreProperties = []string{
		"checksum", "container_format", "disk_format", imageIDMetadataKey, "image_name", "min_disk", "min_ram",
		"name", "size", "visibility", "protected",
	}
	reservedImageNamespaces = []string{"os_glance", "img_signature", "signature_verified"}
)

type imageUploads interface {
	CreateVolumeImage(imageProjectID string, template imagedomain.Image) (imagedomain.Image, error)
	UploadImageData(imageProjectID, imageID, sourceImageID string) error
	Delete(projectID, imageID string) error
}

// UploadRefusedError reports the image service's refusal of the new image.
type UploadRefusedError struct{ Reason error }

func (e *UploadRefusedError) Error() string { return e.Reason.Error() }

func (e *UploadRefusedError) Unwrap() []error { return []error{ErrUploadImageRejected, e.Reason} }

type UploadImageRequest struct {
	ImageName       string
	ContainerFormat string
	DiskFormat      string
	Force           bool
	Visibility      string
	Protected       bool
	RequestID       string
	ImageProjectID  string
}

type UploadedImage struct {
	Volume     domain.Volume
	VolumeType domain.VolumeType
	Image      imagedomain.Image
}

func (s *Service) WithImageUploads(uploads imageUploads) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploads = uploads
	return s
}

func (s *Service) UploadImage(projectID, volumeID string, request UploadImageRequest) (UploadedImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return UploadedImage{}, ErrVolumeNotFound
	}
	imageProjectID := cmp.Or(request.ImageProjectID, projectID)
	var properties map[string]string
	if volume.EncryptionKeyID != "" {
		if request.DiskFormat != "raw" || request.ContainerFormat != "bare" {
			return UploadedImage{}, ErrUploadEncryptedFormat
		}
		properties = map[string]string{
			"cinder_encryption_key_id":              volume.EncryptionKeyID,
			"cinder_encryption_key_deletion_policy": "on_image_deletion",
		}
	}
	properties = uploadImageProperties(volume.ImageMetadata, properties)
	if volume.State != domain.StateAvailable {
		return UploadedImage{}, ErrVolumeStateConflict
	}
	if s.uploads == nil {
		return UploadedImage{}, ErrUploadImageUnavailable
	}
	image, err := s.uploads.CreateVolumeImage(imageProjectID, imagedomain.Image{
		Name:            request.ImageName,
		ContainerFormat: request.ContainerFormat,
		DiskFormat:      request.DiskFormat,
		Visibility:      request.Visibility,
		Protected:       request.Protected,
		Properties:      properties,
	})
	if err != nil {
		return UploadedImage{}, &UploadRefusedError{Reason: err}
	}
	if image.ContainerFormat == compressedContainerFormat {
		return UploadedImage{}, ErrUploadImageCompression
	}
	volumeType, _ := s.findVolumeType(EffectiveVolumeTypeID(volume.TypeID))
	uploaded := UploadedImage{Volume: cloneVolume(volume), VolumeType: volumeType, Image: image}

	sourceImageID := volume.ImageMetadata[imageIDMetadataKey]
	if err := s.uploads.UploadImageData(imageProjectID, image.ID, sourceImageID); err != nil {
		_ = s.uploads.Delete(imageProjectID, image.ID)
		s.recordMessageLocked(messageOrigin{imageProjectID, request.RequestID}, messageVolumeResource, volumeID,
			messageUploadAction, messageUploadFailed)
	}
	s.updateState(volume, domain.StateAvailable)
	return uploaded, nil
}

// uploadImageProperties adds the volume's custom image metadata to the new image.
func uploadImageProperties(metadata, properties map[string]string) map[string]string {
	for key, value := range metadata {
		reserved := slices.ContainsFunc(reservedImageNamespaces, func(namespace string) bool {
			return strings.HasPrefix(key, namespace)
		})
		if _, set := properties[key]; set || reserved || slices.Contains(uploadImageCoreProperties, key) {
			continue
		}
		if properties == nil {
			properties = map[string]string{}
		}
		properties[key] = value
	}
	return properties
}
