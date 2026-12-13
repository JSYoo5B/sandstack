package image

import domain "github.com/JSYoo5B/sandstack/internal/domain/image"

// GetDetail consumes one pending detail failure after checking image visibility.
// Get remains independent for internal image lookups by other services.
func (s *Service) GetDetail(caller Caller, imageID string) (domain.Image, error) {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.authorizedImage(access, "get_image", imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if _, pending := s.unavailableDetails[imageID]; pending {
		delete(s.unavailableDetails, imageID)
		return domain.Image{}, ErrDetailUnavailable
	}
	return snapshot(image), nil
}

// SetUnavailableDetail arms or cancels one failure for a visible detail read.
// Repeated enables preserve one pending failure on the current image.
func (s *Service) SetUnavailableDetail(imageID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.images[imageID]; !exists {
		return ErrImageNotFound
	}
	if enabled {
		s.unavailableDetails[imageID] = struct{}{}
	} else {
		delete(s.unavailableDetails, imageID)
	}
	return nil
}
