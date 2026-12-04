package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

// AuthorizeAdministration refuses operations that Keystone's default policy
// reserves for administrators, which no fixture user is.
func (s *Service) AuthorizeAdministration(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.session(token); err != nil {
		return err
	}
	return ErrForbidden
}

func (s *Service) ListUserGroups(token, userID string) ([]domain.Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if userID != current.userID {
		return nil, ErrForbidden
	}
	return []domain.Group{}, nil
}

func (s *Service) ListProjectTags(token, projectID string) ([]string, error) {
	if _, err := s.GetProject(token, projectID); err != nil {
		return nil, err
	}
	return []string{}, nil
}
