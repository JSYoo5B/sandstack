package image

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// ReplaceProperties gives the image exactly the custom properties, as one
// update by a caller who may modify it.
func (s *Service) ReplaceProperties(caller Caller, imageID string, properties map[string]string) (domain.Image, error) {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.viewableImage(access.viewer(), imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if err := access.enforceImage("modify_image", current); err != nil {
		return domain.Image{}, err
	}
	if !maps.Equal(current.Properties, properties) {
		current.Properties = maps.Clone(properties)
		current.UpdatedAt = s.now().UTC()
		s.images[imageID] = current
	}
	return snapshot(current), nil
}
