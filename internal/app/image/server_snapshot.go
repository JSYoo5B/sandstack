package image

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func (s *Service) CreateSnapshot(projectID string, template domain.Image) (domain.Image, error) {
	template.Visibility = domain.VisibilityPrivate
	return s.createQueued(projectID, template)
}

// CreateSharedSnapshot queues an image owned by one project and shared with
// another, which is added as a pending member.
func (s *Service) CreateSharedSnapshot(projectID, memberID string, template domain.Image) (domain.Image, error) {
	template.Visibility = domain.VisibilityShared
	image, err := s.createQueued(projectID, template)
	if err != nil {
		return domain.Image{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	s.members[image.ID] = map[string]domain.Member{memberID: {
		ImageID: image.ID, MemberID: memberID, Status: domain.MemberPending, CreatedAt: now, UpdatedAt: now,
	}}
	return image, nil
}

func (s *Service) createQueued(projectID string, template domain.Image) (domain.Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := s.allocateID()
	if err != nil {
		return domain.Image{}, err
	}
	now := s.now().UTC()
	image := domain.Image{
		ID:              id,
		ProjectID:       projectID,
		Visibility:      template.Visibility,
		Name:            template.Name,
		ContainerFormat: template.ContainerFormat,
		DiskFormat:      template.DiskFormat,
		MinDiskGiB:      template.MinDiskGiB,
		MinRAMMiB:       template.MinRAMMiB,
		Properties:      maps.Clone(template.Properties),
		Protected:       template.Protected,
		CreatedAt:       now,
		UpdatedAt:       now,
		Queued:          true,
	}
	s.images[id] = image
	return snapshot(image), nil
}

func (s *Service) CompleteSnapshot(
	projectID, imageID, sourceImageID, containerFormat, diskFormat string, properties map[string]string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, ok := s.images[imageID]
	if !ok || projectID != image.ProjectID {
		return ErrImageNotFound
	}
	if !image.Queued || image.Deactivated {
		return ErrImageUploadState
	}
	data := s.payloads[sourceImageID]
	image.ContainerFormat = containerFormat
	image.DiskFormat = diskFormat
	image.Properties = maps.Clone(image.Properties)
	if image.Properties == nil {
		image.Properties = map[string]string{}
	}
	maps.Copy(image.Properties, properties)
	image.Queued = false
	setPayload(&image, data)
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	s.payloads[imageID] = data
	return nil
}
