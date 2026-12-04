package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) ListCredentials(token string, filter domain.CredentialFilter) ([]domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ec2Credentials == nil {
		return nil, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if current.credential != nil {
		return []domain.EC2Credential{}, nil
	}
	return slices.DeleteFunc(s.ec2Credentials.ListForUser(current.userID()), func(credential domain.EC2Credential) bool {
		return !filter.Matches(credential)
	}), nil
}

func (s *Service) GetCredential(token, credentialID string) (domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.ownedEC2CredentialByID(token, credentialID)
}

func (s *Service) DeleteCredential(token, credentialID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, err := s.ownedEC2CredentialByID(token, credentialID)
	if err != nil {
		return err
	}
	s.ec2Credentials.Remove(credential.Access)
	return nil
}

func (s *Service) ownedEC2CredentialByID(token, credentialID string) (domain.EC2Credential, error) {
	if s.ec2Credentials == nil {
		return domain.EC2Credential{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.EC2Credential{}, err
	}
	owned := s.ec2Credentials.ListForUser(current.userID())
	i := slices.IndexFunc(owned, func(credential domain.EC2Credential) bool {
		return credential.CredentialID() == credentialID
	})
	if i < 0 {
		return domain.EC2Credential{}, ErrForbidden
	}
	if current.credential != nil {
		return domain.EC2Credential{}, ErrDelegatedCredentialAccess
	}
	return owned[i], nil
}
