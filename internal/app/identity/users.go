package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

func (s *Service) GetUser(token, userID string) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.User{}, err
	}
	owner, found := s.accountForUserID(userID)
	if !found || userID != current.userID {
		return domain.User{}, ErrForbidden
	}
	return owner.fixture.User, nil
}
