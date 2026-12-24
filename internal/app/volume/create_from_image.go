package volume

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const bytesPerGiB int64 = 1 << 30

var (
	ErrVolumeSourceImageUnavailable = errors.New("source image must be visible and active")
	ErrVolumeSourceImageSize        = errors.New("volume size is smaller than the source image needs")
)

type imageLookup interface {
	Get(projectID, imageID string) (imagedomain.Image, error)
	AdminGet(imageID string) (imagedomain.Image, error)
	IDsByName(projectID string, admin bool, name string) []string
}

func (s *Service) sourceImage(projectID string, admin bool, imageID string) (imagedomain.Image, error) {
	if admin {
		return s.images.AdminGet(imageID)
	}
	return s.images.Get(projectID, imageID)
}

// AmbiguousImageNameError reports an image reference that names several images.
type AmbiguousImageNameError struct {
	Name string
}

func (e AmbiguousImageNameError) Error() string {
	return "Multiple matches found for '" + e.Name + "', use an ID to be more specific."
}

// resolveImageReference takes an image ID, a URL that ends in one, or an image name.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L282-L323
func (s *Service) resolveImageReference(projectID string, admin bool, reference string) (string, error) {
	if s.images == nil {
		return "", ErrVolumeSourceImageUnavailable
	}
	imageID := reference[strings.LastIndex(reference, "/")+1:]
	if image, err := s.sourceImage(projectID, admin, imageID); err == nil && image.ID == imageID {
		return imageID, nil
	}
	ids := s.images.IDsByName(projectID, admin, reference)
	switch len(ids) {
	case 0:
		return "", ErrVolumeSourceImageUnavailable
	case 1:
		return ids[0], nil
	default:
		return "", AmbiguousImageNameError{Name: reference}
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L1101-L1135
type VolumeSourceImageError struct {
	Reason string
	kind   error
}

func (e VolumeSourceImageError) Error() string { return "Invalid input received: " + e.Reason }

func (e VolumeSourceImageError) Unwrap() error { return e.kind }

// CreateFromImage captures the active source image's metadata for provisioning.
func (s *Service) CreateFromImage(
	projectID, userID, imageID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	return s.createFromImage(owner{projectID: projectID, userID: userID}, "", imageID, name, description, size, metadata)
}

func (s *Service) CreateServerVolume(
	projectID, userID string, source domain.ServerVolumeSource,
) (domain.Volume, error) {
	volume, err := s.CreateVolume(projectID, userID, CreateRequest{
		ImageID: source.ImageID, SnapshotID: source.SnapshotID, Size: source.Size, VolumeType: source.VolumeType,
		Admin: source.Admin,
	})
	if err != nil {
		return domain.Volume{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := s.volumes[volume.ID]
	stored.Name = domain.NullableText{Value: source.Name, Valid: true}
	stored.Description = domain.NullableText{Valid: true}
	s.volumes[volume.ID] = stored
	return cloneVolume(stored), nil
}

func (s *Service) createFromImage(
	creator owner, typeID, imageID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	if size <= 0 {
		return domain.Volume{}, ErrInvalidVolumeSize
	}
	if creator.groupRefusal != nil {
		return domain.Volume{}, creator.groupRefusal
	}
	if s.images == nil {
		return domain.Volume{}, ErrVolumeSourceImageUnavailable
	}
	image, err := s.sourceImage(creator.projectID, creator.admin, imageID)
	if err != nil || imageID == "" || image.ID != imageID {
		return domain.Volume{}, ErrVolumeSourceImageUnavailable
	}
	if image.Status() != "active" {
		return domain.Volume{}, VolumeSourceImageError{
			Reason: fmt.Sprintf("Image %s is not active.", image.ID), kind: ErrVolumeSourceImageUnavailable,
		}
	}
	minimumGiB := image.Size / bytesPerGiB
	if image.Size%bytesPerGiB > 0 {
		minimumGiB++
	}
	if int64(size) < minimumGiB {
		return domain.Volume{}, VolumeSourceImageError{Reason: fmt.Sprintf(
			"Size of specified image %dGB is larger than volume size %dGB.", minimumGiB, size),
			kind: ErrVolumeSourceImageSize,
		}
	}
	if size < image.MinDiskGiB {
		return domain.Volume{}, VolumeSourceImageError{Reason: fmt.Sprintf(
			"Volume size %dGB cannot be smaller than the image minDisk size %dGB.", size, image.MinDiskGiB),
			kind: ErrVolumeSourceImageSize,
		}
	}
	if err := checkImageVirtualSize(image, size); err != nil {
		return domain.Volume{}, err
	}
	source := domain.ImageSource{
		ID:              image.ID,
		Name:            image.Name,
		Checksum:        image.Checksum,
		ContainerFormat: image.ContainerFormat,
		DiskFormat:      image.DiskFormat,
		Size:            image.Size,
		MinDiskGiB:      image.MinDiskGiB,
		MinRAMMiB:       image.MinRAMMiB,
		Properties:      maps.Clone(image.Properties),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	provenance := volumeSource{imageMetadata: source.Metadata(), typeID: typeID}
	return s.acceptCreationLocked(s.createVolume(creator, name, description, size, metadata, provenance))
}
