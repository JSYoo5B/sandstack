package image

import (
	"errors"
	"maps"
	"regexp"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const imageIDAttempts = 8

var (
	ErrImageIDGeneration = errors.New("image ID generation failed")
	imageIDPattern       = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

type CreateOptions struct {
	Name            string
	ContainerFormat string
	DiskFormat      string
	MinDiskGiB      int
	MinRAMMiB       int
	Protected       bool
	Hidden          bool
	Visibility      string
	Owner           *Owner
	Properties      map[string]string
}

// Create stores a queued image record before image bytes are available.
func (s *Service) Create(projectID string, options CreateOptions) (domain.Image, error) {
	if options.Visibility == domain.VisibilityPublic {
		return domain.Image{}, ErrImagePublicize
	}
	return s.create(projectID, options)
}

func (s *Service) CreateImage(caller Caller, options CreateOptions) (domain.Image, error) {
	access := authorize(caller)
	target := access.createTarget(options.Visibility, options.Owner)
	if err := access.enforce("add_image", target); err != nil {
		if options.Owner != nil && (options.Owner.Null || options.Owner.ProjectID != access.projectID) {
			return domain.Image{}, &OwnerCreateForbiddenError{Owner: *options.Owner}
		}
		return domain.Image{}, err
	}
	if err := access.enforceVisibility(options.Visibility, target); err != nil {
		return domain.Image{}, err
	}
	projectID := access.projectID
	if options.Owner != nil {
		projectID = options.Owner.projectID()
	}
	return s.create(projectID, options)
}

func (s *Service) create(projectID string, options CreateOptions) (domain.Image, error) {
	visibility := options.Visibility
	if visibility == "" {
		visibility = domain.VisibilityShared
	}
	if err := checkVisibility(visibility); err != nil {
		return domain.Image{}, err
	}
	if attempted := countedProperties(options.Properties); attempted > MaxImageProperties {
		return domain.Image{}, &PropertyQuotaError{Attempted: attempted, Maximum: MaxImageProperties}
	}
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
		Visibility:      visibility,
		Name:            options.Name,
		ContainerFormat: options.ContainerFormat,
		DiskFormat:      options.DiskFormat,
		MinDiskGiB:      options.MinDiskGiB,
		MinRAMMiB:       options.MinRAMMiB,
		CreatedAt:       now,
		UpdatedAt:       now,
		Queued:          true,
		Protected:       options.Protected,
		Hidden:          options.Hidden,
	}
	if len(options.Properties) != 0 {
		image.Properties = maps.Clone(options.Properties)
	}
	s.images[id] = image
	return snapshot(image), nil
}

// allocateID runs with the write lock held.
func (s *Service) allocateID() (string, error) {
	if s.newID == nil {
		return "", ErrImageIDGeneration
	}
	for range imageIDAttempts {
		id := s.newID()
		if !imageIDPattern.MatchString(id) {
			return "", ErrImageIDGeneration
		}
		_, exists := s.images[id]
		_, deleted := s.deletedIDs[id]
		if id != s.seed.ID && !exists && !deleted {
			return id, nil
		}
	}
	return "", ErrImageIDGeneration
}
