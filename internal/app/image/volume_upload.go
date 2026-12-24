package image

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

var ErrImageFormat = errors.New("image container or disk format is not supported")

// CreateVolumeImage refuses the luks container, which Glance accepts only with
// encryption properties that Cinder does not send.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L152-L158
func (s *Service) CreateVolumeImage(projectID string, template domain.Image) (domain.Image, error) {
	if template.ContainerFormat != "" && !slices.Contains(domain.ContainerFormats(), template.ContainerFormat) {
		return domain.Image{}, ErrImageFormat
	}
	if template.ContainerFormat == domain.ContainerFormatLUKS {
		return domain.Image{}, ErrImageFormat
	}
	if template.DiskFormat != "" && !slices.Contains(domain.DiskFormats(), template.DiskFormat) {
		return domain.Image{}, ErrImageFormat
	}
	if template.Visibility == "" {
		template.Visibility = domain.VisibilityShared
	}
	return s.createQueued(projectID, template)
}

func (s *Service) UploadImageData(projectID, imageID, sourceImageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return err
	}
	if err := checkUploadState(image); err != nil {
		return err
	}
	data := s.payloads[sourceImageID]
	image.Queued = false
	setPayload(&image, data)
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	s.payloads[imageID] = data
	return nil
}
