package image

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func (s *Service) CreateSnapshot(projectID string, template domain.Image) (domain.Image, error) {
	template.Visibility = domain.VisibilityPrivate
	return s.createQueued(projectID, template)
}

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

// createQueued stores the image that Nova or Cinder creates before its upload,
// and refuses it as Glance refuses their create request.
func (s *Service) createQueued(projectID string, template domain.Image) (domain.Image, error) {
	if err := checkServiceImage(projectID, template); err != nil {
		return domain.Image{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	id := template.ID
	if id == "" {
		var err error
		if id, err = s.allocateID(); err != nil {
			return domain.Image{}, err
		}
	} else if s.idTaken(id) {
		return domain.Image{}, &ImageExistsError{ID: id}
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

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L226-L261
func checkServiceImage(projectID string, template domain.Image) error {
	if err := CheckEncryption(CreateOptions{
		ContainerFormat: template.ContainerFormat,
		DiskFormat:      template.DiskFormat,
		Visibility:      template.Visibility,
		Properties:      template.Properties,
	}); err != nil {
		return err
	}
	if attempted := countedProperties(template.Properties); attempted > MaxImageProperties {
		return &PropertyQuotaError{Attempted: attempted, Maximum: MaxImageProperties}
	}
	template.ProjectID = projectID
	return checkStoredImage(domain.Image{}, template)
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
