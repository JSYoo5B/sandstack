package identity

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ErrDelegatedToken = errors.New("delegated identity token cannot be used for token authentication")

func (s *Service) AuthenticateToken(auth domain.TokenAuth) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	project, found := s.project(auth.Project)
	if !found {
		return domain.Token{}, ErrNoProjectAccess
	}
	proof, err := s.subjectToken(auth.ID, false)
	if err != nil {
		return domain.Token{}, err
	}
	if proof.ApplicationCredential != nil {
		return domain.Token{}, ErrDelegatedToken
	}
	if project.ID != proof.Fixture.Project.ID {
		return domain.Token{}, ErrNoProjectAccess
	}
	return s.issue(proof.Fixture, nil, &proof)
}
