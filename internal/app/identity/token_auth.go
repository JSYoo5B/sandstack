package identity

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ErrDelegatedToken = errors.New("delegated identity token cannot be used for token authentication")

func (s *Service) AuthenticateToken(auth domain.TokenAuth) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unscoped := auth.Project == (domain.Selector{}) && !auth.UnavailableScope
	var project domain.Project
	if !unscoped && !auth.UnavailableScope {
		var found bool
		project, found = s.project(auth.Project)
		if !found {
			return domain.Token{}, ErrNoProjectAccess
		}
	}
	proof, err := s.subjectToken(auth.ID, false)
	if err != nil {
		return domain.Token{}, err
	}
	if proof.ApplicationCredential != nil {
		return domain.Token{}, ErrDelegatedToken
	}
	if auth.UnavailableScope {
		return domain.Token{}, ErrNoProjectAccess
	}
	owner, _ := s.accountForUserID(proof.Fixture.User.ID)
	if !unscoped && project.ID != owner.fixture.Project.ID {
		return domain.Token{}, ErrNoProjectAccess
	}
	return s.issue(owner.fixture, nil, &proof, unscoped)
}
