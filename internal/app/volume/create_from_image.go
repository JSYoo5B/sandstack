package volume

import (
	"errors"
	"maps"

	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const bytesPerGiB int64 = 1 << 30

var (
	ErrVolumeSourceImageUnavailable = errors.New("source image must be visible and active")
	ErrVolumeSourceImageSize        = errors.New("volume size is smaller than required by the source image")
)

type imageLookup interface {
	Get(projectID, imageID string) (imagedomain.Image, error)
	AdminGet(imageID string) (imagedomain.Image, error)
}

func (s *Service) sourceImage(projectID string, admin bool, imageID string) (imagedomain.Image, error) {
	if admin {
		return s.images.AdminGet(imageID)
	}
	return s.images.Get(projectID, imageID)
}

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
	if s.images == nil {
		return domain.Volume{}, ErrVolumeSourceImageUnavailable
	}
	image, err := s.sourceImage(creator.projectID, creator.admin, imageID)
	if err != nil || imageID == "" || image.ID != imageID || image.Status() != "active" {
		return domain.Volume{}, ErrVolumeSourceImageUnavailable
	}
	minimumGiB := image.Size / bytesPerGiB
	if image.Size%bytesPerGiB > 0 {
		minimumGiB++
	}
	if int64(size) < minimumGiB || size < image.MinDiskGiB {
		return domain.Volume{}, ErrVolumeSourceImageSize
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
