package image

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

var ErrImageFormat = errors.New("The image service rejected the container_format or disk_format.")

func (s *Service) CreateVolumeImage(projectID string, template domain.Image) (domain.Image, error) {
	if template.ContainerFormat != "" && !slices.Contains(domain.ContainerFormats(), template.ContainerFormat) {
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
