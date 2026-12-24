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
	ID              string
	Name            string
	NameNull        bool
	Tags            []string
	ContainerFormat string
	DiskFormat      string
	MinDiskGiB      int
	MinRAMMiB       int
	MinimumRefusal  error
	FactoryRefusal  error
	Protected       bool
	Hidden          bool
	Visibility      string
	Owner           *Owner
	Properties      map[string]string
	NullProperties  map[string]bool
}

// Create stores a queued image record before image bytes are available.
func (s *Service) Create(projectID string, options CreateOptions) (domain.Image, error) {
	if options.Visibility == domain.VisibilityPublic {
		return domain.Image{}, ErrImagePublicize
	}
	return s.create(projectID, options, false)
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
	return s.create(projectID, options, true)
}

// create checks the stored values only for public requests; other services
// report such refusals in their own terms.
func (s *Service) create(projectID string, options CreateOptions, checked bool) (domain.Image, error) {
	if options.FactoryRefusal != nil {
		return domain.Image{}, options.FactoryRefusal
	}
	visibility := options.Visibility
	if visibility == "" {
		visibility = domain.VisibilityShared
	}
	if err := checkVisibility(visibility); err != nil {
		return domain.Image{}, err
	}
	if len(options.Tags) > MaxImageTags {
		return domain.Image{}, &TagLimitError{Attempted: len(options.Tags), Maximum: MaxImageTags}
	}
	if options.MinimumRefusal != nil {
		return domain.Image{}, options.MinimumRefusal
	}
	if attempted := countedProperties(options.Properties); attempted > MaxImageProperties {
		return domain.Image{}, &PropertyQuotaError{Attempted: attempted, Maximum: MaxImageProperties}
	}
	if checked {
		if err := checkStoredImage(domain.Image{}, domain.Image{
			Name: options.Name, ProjectID: projectID, Properties: options.Properties,
			MinDiskGiB: options.MinDiskGiB, MinRAMMiB: options.MinRAMMiB,
		}); err != nil {
			return domain.Image{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	id := options.ID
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
		Visibility:      visibility,
		Name:            options.Name,
		NameNull:        options.NameNull,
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
		image.NullProperties = maps.Clone(options.NullProperties)
	}
	if checked {
		if err := checkStoredTags(options.Tags); err != nil {
			s.images[id] = image
			return domain.Image{}, err
		}
	}
	if len(options.Tags) != 0 {
		image.Tags = normalizeTags(options.Tags)
	}
	s.images[id] = image
	return snapshot(image), nil
}

// ImageExistsError refuses a requested ID that a present or deleted image holds.
type ImageExistsError struct{ ID string }

func (e *ImageExistsError) Error() string { return "Image ID " + e.ID + " already exists!" }

// idTaken runs with the lock held.
func (s *Service) idTaken(id string) bool {
	_, exists := s.images[id]
	_, deleted := s.deletedIDs[id]
	return id == s.seed.ID || exists || deleted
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
		if !s.idTaken(id) {
			return id, nil
		}
	}
	return "", ErrImageIDGeneration
}
