package identity

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrEC2CredentialNotFound     = errors.New("EC2 credential not found")
	ErrEC2AccessKeyNotFound      = errors.New("EC2 access key not found")
	ErrEC2CredentialGeneration   = errors.New("EC2 credential generation failed")
	ErrEC2CredentialsUnavailable = errors.New("EC2 credentials are not configured")
	ErrDelegatedCredentialAccess = RefusedError{
		Message: "You are not authorized to perform the requested action: " +
			"Delegated tokens cannot access credentials directly.",
	}
	ErrProjectNotFound = errors.New("project not found")
	ErrUserNotFound    = errors.New("user not found")
)

type CredentialStore interface {
	Add(credential domain.CredentialRecord) bool
	Get(id string) (domain.CredentialRecord, bool)
	List() []domain.CredentialRecord
	Update(credential domain.CredentialRecord) bool
	Remove(id string) bool
	RemoveUser(userID string)
	RemoveProject(projectID string)
	Clear()
}

func (s *Service) WithCredentials(store CredentialStore, keys func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.credentialRecords = store
	s.ec2Keys = keys
	return s
}

func (s *Service) CreateEC2Credential(token, userID string, projectID *string) (domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.credentialRecords == nil || s.ec2Keys == nil {
		return domain.EC2Credential{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.EC2Credential{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:ec2_create_credential",
		PathParams: map[string]string{"user_id": userID},
		Target:     map[string]any{"credential": map[string]any{"user_id": userID}},
	}); err != nil {
		return domain.EC2Credential{}, err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return domain.EC2Credential{}, ErrUserNotFound
	}
	if projectID == nil {
		return domain.EC2Credential{}, ErrProjectNotFound
	}
	project, found := s.resources.GetProject(*projectID)
	if !found || project.IsDomain {
		return domain.EC2Credential{}, ErrProjectNotFound
	}
	if current.delegated() {
		return domain.EC2Credential{}, ErrDelegatedCredentialAccess
	}

	access, secret := s.ec2Keys(), s.ec2Keys()
	if access == "" || secret == "" || access == secret {
		return domain.EC2Credential{}, ErrEC2CredentialGeneration
	}
	record := domain.CredentialRecord{
		ID:        domain.EC2CredentialID(access),
		UserID:    userID,
		ProjectID: project.ID,
		Type:      domain.EC2CredentialType,
		Blob: encodeBlob(blobObject{
			{key: "access", value: access}, {key: "secret", value: secret}, {key: "trust_id", value: nil},
		}),
	}
	if !s.credentialRecords.Add(record) {
		return domain.EC2Credential{}, ErrEC2CredentialGeneration
	}
	return ec2View(record), nil
}

func (s *Service) ListEC2Credentials(token, userID string) ([]domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.credentialRecords == nil {
		return nil, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:ec2_list_credentials",
		PathParams: map[string]string{"user_id": userID},
	}); err != nil {
		return nil, err
	}
	if current.delegated() {
		return nil, ErrDelegatedCredentialAccess
	}
	if _, found := s.resources.GetUser(userID); !found {
		return nil, ErrUserNotFound
	}
	credentials := []domain.EC2Credential{}
	for _, record := range s.credentialRecords.List() {
		if record.UserID == userID && record.Type == domain.EC2CredentialType {
			credentials = append(credentials, ec2View(record))
		}
	}
	return credentials, nil
}

func (s *Service) GetEC2Credential(token, userID, access string) (domain.EC2Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.ec2Credential(token, userID, access, "identity:ec2_get_credential")
	return ec2View(record), err
}

func (s *Service) DeleteEC2Credential(token, userID, access string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.ec2Credential(token, userID, access, "identity:ec2_delete_credential")
	if err != nil {
		return err
	}
	s.credentialRecords.Remove(record.ID)
	return nil
}

func (s *Service) ec2Credential(token, userID, access, action string) (domain.CredentialRecord, error) {
	if s.credentialRecords == nil {
		return domain.CredentialRecord{}, ErrEC2CredentialsUnavailable
	}
	current, err := s.session(token)
	if err != nil {
		return domain.CredentialRecord{}, err
	}
	record, found := s.credentialRecords.Get(domain.EC2CredentialID(access))
	if !found {
		return domain.CredentialRecord{}, ErrEC2CredentialNotFound
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"user_id": userID, "credential_id": access},
		Target:     map[string]any{"credential": CredentialTarget(record)},
	}); err != nil {
		return domain.CredentialRecord{}, err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return domain.CredentialRecord{}, ErrUserNotFound
	}
	if record.Type != domain.EC2CredentialType {
		return domain.CredentialRecord{}, ErrEC2AccessKeyNotFound
	}
	if current.delegated() {
		return domain.CredentialRecord{}, ErrDelegatedCredentialAccess
	}
	return record, nil
}

func ec2View(record domain.CredentialRecord) domain.EC2Credential {
	view := domain.EC2Credential{UserID: record.UserID, ProjectID: record.ProjectID}
	if blob, err := decodeBlob(record.Blob); err == nil {
		if object, ok := blob.(blobObject); ok {
			access, _ := object.get("access")
			secret, _ := object.get("secret")
			view.Access, _ = access.(string)
			view.Secret, _ = secret.(string)
		}
	}
	return view
}
