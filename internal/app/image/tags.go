package image

import (
	"errors"
	"fmt"
	"slices"
)

// MaxImageTags is the Glance image_tag_quota default.
const MaxImageTags = 128

var ErrImageTagNotFound = errors.New("image tag not found")

type TagLimitError struct {
	Attempted int
	Maximum   int
}

func (e *TagLimitError) Error() string {
	return fmt.Sprintf(
		"The limit has been exceeded on the number of allowed image tags. Attempted: %d, Maximum: %d",
		e.Attempted, e.Maximum,
	)
}

// AddTag adds one tag to a modifiable image and refreshes updated_at even when the tag exists.
func (s *Service) AddTag(caller Caller, imageID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.authorizedImage(authorize(caller), "modify_image", imageID)
	if err != nil {
		return err
	}
	tags := normalizeTags(append(slices.Clone(image.Tags), tag))
	if len(tags) > MaxImageTags {
		return &TagLimitError{Attempted: len(tags), Maximum: MaxImageTags}
	}
	image.UpdatedAt = s.now().UTC()
	if err := checkStoredTags([]string{tag}); err != nil {
		s.images[imageID] = image
		return err
	}
	image.Tags = tags
	s.images[imageID] = image
	return nil
}

// RemoveTag removes one tag from a modifiable image.
func (s *Service) RemoveTag(caller Caller, imageID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.authorizedImage(authorize(caller), "modify_image", imageID)
	if err != nil {
		return err
	}
	index, found := slices.BinarySearch(image.Tags, tag)
	if !found {
		return ErrImageTagNotFound
	}
	image.Tags = slices.Delete(slices.Clone(image.Tags), index, index+1)
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	return nil
}
