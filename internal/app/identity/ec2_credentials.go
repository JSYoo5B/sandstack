package identity

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const ec2CredentialRole = "member"

var (
	ErrEC2CredentialNotFound     = errors.New("EC2 credential not found")
	ErrEC2CredentialGeneration   = errors.New("EC2 credential generation failed")
	ErrEC2CredentialsUnavailable = errors.New("EC2 credentials are not configured")
	ErrDelegatedCredentialAccess = errors.New("delegated tokens cannot access credentials directly")
	ErrProjectNotFound           = errors.New("project not found")
	ErrUserNotFound              = errors.New("user not found")
)

type EC2CredentialStore interface {
	Add(credential domain.EC2Credential) bool
	Get(access string) (domain.EC2Credential, bool)
	ListForUser(userID string) []domain.EC2Credential
	Remove(access string) bool
	RemoveUser(userID string)
	RemoveProject(projectID string)
	Clear()
}

func (s *Service) WithEC2Credentials(store EC2CredentialStore, keys func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ec2Credentials = store
	s.ec2Keys = keys
	return s
}

func (s *Service) CreateEC2Credential(token, userID string, projectID *string) (domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ec2Credentials == nil || s.ec2Keys == nil {
		return domain.EC2Credential{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.EC2Credential{}, err
	}
	if userID != current.userID() || !current.hasRole(ec2CredentialRole) {
		return domain.EC2Credential{}, ErrForbidden
	}
	if projectID == nil {
		return domain.EC2Credential{}, ErrProjectNotFound
	}
	project, found := s.resources.GetProject(*projectID)
	if !found || project.IsDomain {
		return domain.EC2Credential{}, ErrProjectNotFound
	}
	if current.credential != nil {
		return domain.EC2Credential{}, ErrDelegatedCredentialAccess
	}

	access, secret := s.ec2Keys(), s.ec2Keys()
	if access == "" || secret == "" || access == secret {
		return domain.EC2Credential{}, ErrEC2CredentialGeneration
	}
	credential := domain.EC2Credential{
		Access: access, Secret: secret, UserID: current.userID(), ProjectID: project.ID,
	}
	if !s.ec2Credentials.Add(credential) {
		return domain.EC2Credential{}, ErrEC2CredentialGeneration
	}
	return credential, nil
}

func (s *Service) ListEC2Credentials(token, userID string) ([]domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ec2Credentials == nil {
		return nil, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if userID != current.userID() {
		return nil, ErrForbidden
	}
	if current.credential != nil {
		return nil, ErrDelegatedCredentialAccess
	}
	return s.ec2Credentials.ListForUser(userID), nil
}

func (s *Service) GetEC2Credential(token, userID, access string) (domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.ownedEC2Credential(token, userID, access, false)
}

func (s *Service) DeleteEC2Credential(token, userID, access string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, err := s.ownedEC2Credential(token, userID, access, true)
	if err != nil {
		return err
	}
	s.ec2Credentials.Remove(credential.Access)
	return nil
}

func (s *Service) ownedEC2Credential(
	token, userID, access string, requireRole bool,
) (domain.EC2Credential, error) {
	if s.ec2Credentials == nil {
		return domain.EC2Credential{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.EC2Credential{}, err
	}
	credential, exists := s.ec2Credentials.Get(access)
	if !exists {
		return domain.EC2Credential{}, ErrEC2CredentialNotFound
	}
	if credential.UserID != current.userID() || (requireRole && !current.hasRole(ec2CredentialRole)) {
		return domain.EC2Credential{}, ErrForbidden
	}
	if _, found := s.resources.GetUser(userID); !found {
		return domain.EC2Credential{}, ErrUserNotFound
	}
	if current.credential != nil {
		return domain.EC2Credential{}, ErrDelegatedCredentialAccess
	}
	return credential, nil
}
