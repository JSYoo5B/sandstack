package identity

import (
	"errors"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrSubjectTokenNotFound = errors.New("subject identity token not found")
	ErrEmptySubjectToken    = errors.New("subject identity token is empty")
)

func (s *Service) GetToken(callerID, subjectID string, allowExpired bool) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.tokenDetails(callerID, subjectID, allowExpired)
}

// tokenDetails runs with the service mutex held.
func (s *Service) tokenDetails(callerID, subjectID string, allowExpired bool) (domain.Token, error) {
	caller, err := s.session(callerID)
	if err != nil {
		return domain.Token{}, err
	}
	subject, err := s.subjectToken(subjectID, allowExpired)
	if err != nil {
		return domain.Token{}, err
	}
	if caller.userID != subject.Fixture.User.ID {
		return domain.Token{}, ErrForbidden
	}
	return subject, nil
}

// subjectToken runs with the service mutex held.
func (s *Service) subjectToken(subjectID string, allowExpired bool) (domain.Token, error) {
	if subjectID == "" {
		return domain.Token{}, ErrEmptySubjectToken
	}
	expiryWindow := time.Duration(0)
	if allowExpired {
		expiryWindow = domain.AllowExpiredTokenWindow
	}
	record, exists := s.store.Lookup(subjectID, s.now(), expiryWindow)
	if !exists {
		return domain.Token{}, ErrSubjectTokenNotFound
	}
	owner, found := s.accountForUserID(record.UserID)
	if !found {
		s.store.Remove(subjectID)
		return domain.Token{}, ErrSubjectTokenNotFound
	}
	var credential *domain.ApplicationCredential
	if record.CredentialID != "" {
		stored, found := s.credentials.Get(record.CredentialID)
		if !found {
			s.store.Remove(subjectID)
			return domain.Token{}, ErrSubjectTokenNotFound
		}
		credential = cloneTokenCredential(stored)
	}
	return domain.Token{
		ID:                    record.ID,
		AuditID:               record.AuditID,
		AuditChainID:          record.AuditChainID,
		IssuedAt:              record.IssuedAt,
		ExpiresAt:             record.ExpiresAt,
		Fixture:               owner.fixture,
		ApplicationCredential: credential,
	}, nil
}

func cloneTokenCredential(credential domain.ApplicationCredential) *domain.ApplicationCredential {
	credential.Roles = slices.Clone(credential.Roles)
	credential.SecretSalt = slices.Clone(credential.SecretSalt)
	credential.SecretHash = slices.Clone(credential.SecretHash)
	if credential.Description != nil {
		description := *credential.Description
		credential.Description = &description
	}
	if credential.ExpiresAt != nil {
		expiresAt := *credential.ExpiresAt
		credential.ExpiresAt = &expiresAt
	}
	if credential.Unrestricted != nil {
		unrestricted := *credential.Unrestricted
		credential.Unrestricted = &unrestricted
	}
	return &credential
}
