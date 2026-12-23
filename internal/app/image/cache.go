package image

import "github.com/JSYoo5B/sandstack/internal/app/policy"

// AuthorizeCache applies an image cache rule. The sandbox caches no images, so
// an allowed caller has nothing further to reach.
func (s *Service) AuthorizeCache(caller Caller, rule string) error {
	return authorize(caller).enforce(rule, policy.Target{})
}

// AuthorizeCacheImage applies an image cache rule to an image the caller sees.
func (s *Service) AuthorizeCacheImage(caller Caller, rule, imageID string) error {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.viewableImage(access.viewer(), imageID)
	if err != nil {
		return err
	}
	return access.enforce(rule, access.imageTarget(image))
}
