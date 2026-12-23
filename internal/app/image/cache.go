package image

import "github.com/JSYoo5B/sandstack/internal/app/policy"

func (s *Service) AuthorizeCache(caller Caller, rule string) error {
	return authorize(caller).enforce(rule, policy.Target{})
}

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
