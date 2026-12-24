package identity

import (
	"crypto/pbkdf2"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	secretBytes      = 64
	secretSaltBytes  = 16
	secretHashRounds = 25000
	secretHashBytes  = sha512.Size
)

var (
	ErrForbidden                       = errors.New("identity action is forbidden")
	ErrRestrictedApplicationCredential = fmt.Errorf("%w: restricted application credential", ErrForbidden)
	ErrApplicationCredentialNotFound   = errors.New("application credential not found")
	ErrApplicationCredentialExists     = errors.New("application credential name already exists")
	ErrInvalidApplicationCredential    = errors.New("invalid application credential")
	ErrRoleNotFound                    = errors.New("role not found")
	ErrUnassignedRole                  = fmt.Errorf("%w: unassigned role", ErrInvalidApplicationCredential)
	ErrExpiredApplicationCredential    = fmt.Errorf("%w: expiration in the past", ErrInvalidApplicationCredential)
	ErrMalformedExpiration             = fmt.Errorf("%w: malformed expiration", ErrInvalidApplicationCredential)
	ErrApplicationCredentialGeneration = errors.New("application credential generation failed")
)

type UnknownRoleError struct {
	Name string
}

func (e UnknownRoleError) Error() string {
	return "role " + e.Name + " not found"
}

func (e UnknownRoleError) Is(target error) bool {
	return target == ErrRoleNotFound
}

type ApplicationCredentialStore interface {
	Add(credential domain.ApplicationCredential) bool
	Get(id string) (domain.ApplicationCredential, bool)
	List(userID, name string) []domain.ApplicationCredential
	ListAll() []domain.ApplicationCredential
	Remove(id string) bool
	Clear()
	AddAccessRule(rule domain.AccessRule) bool
	GetAccessRule(id string) (domain.AccessRule, bool)
	ListAccessRules(userID string) []domain.AccessRule
	RemoveAccessRule(id string) bool
}

func (s *Service) CreateApplicationCredential(
	token, userID string, request domain.ApplicationCredentialRequest,
) (domain.ApplicationCredential, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.session(token)
	if err != nil {
		return domain.ApplicationCredential{}, "", err
	}
	if err := s.enforce(session, PolicyRequest{
		Action:     "identity:create_application_credential",
		PathParams: map[string]string{"user_id": userID},
	}); err != nil {
		return domain.ApplicationCredential{}, "", err
	}
	if err := blockDelegatedApplicationCredentials(session); err != nil {
		return domain.ApplicationCredential{}, "", err
	}
	if session.restricted() {
		return domain.ApplicationCredential{}, "", ErrRestrictedApplicationCredential
	}
	if userID != session.userID() {
		return domain.ApplicationCredential{}, "", forbiddenAction(
			"Cannot create an application credential for another user.")
	}
	roles, repeatedRole, err := s.credentialRoles(session, request.Roles)
	if err != nil {
		return domain.ApplicationCredential{}, "", err
	}
	if request.InvalidExpiration {
		return domain.ApplicationCredential{}, "", ErrMalformedExpiration
	}
	if request.ExpiresAt != nil && request.ExpiresAt.Before(s.now()) {
		return domain.ApplicationCredential{}, "", ErrExpiredApplicationCredential
	}
	rules, created, err := s.resolveAccessRules(session.userID(), request)
	if err != nil {
		return domain.ApplicationCredential{}, "", err
	}

	secret := request.Secret
	if secret == "" {
		generated := make([]byte, secretBytes)
		if _, err := io.ReadFull(s.entropy, generated); err != nil {
			return domain.ApplicationCredential{}, "", ErrApplicationCredentialGeneration
		}
		secret = base64.RawURLEncoding.EncodeToString(generated)
	}
	id := make([]byte, 16)
	salt := make([]byte, secretSaltBytes)
	if _, err := io.ReadFull(s.entropy, id); err != nil {
		return domain.ApplicationCredential{}, "", ErrApplicationCredentialGeneration
	}
	if _, err := io.ReadFull(s.entropy, salt); err != nil {
		return domain.ApplicationCredential{}, "", ErrApplicationCredentialGeneration
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	hash, err := hashSecret(secret, salt)
	if err != nil {
		return domain.ApplicationCredential{}, "", ErrApplicationCredentialGeneration
	}

	credential := domain.ApplicationCredential{
		ID:           hex.EncodeToString(id),
		Name:         request.Name,
		Description:  request.Description,
		UserID:       session.userID(),
		ProjectID:    session.projectID(),
		Roles:        roles,
		ExpiresAt:    request.ExpiresAt,
		Unrestricted: request.Unrestricted,
		System:       request.System,
		AccessRules:  rules,
		SecretSalt:   salt,
		SecretHash:   hash,
	}
	if repeatedRole || !s.credentials.Add(credential) {
		return domain.ApplicationCredential{}, "", ErrApplicationCredentialExists
	}
	for _, rule := range created {
		s.credentials.AddAccessRule(rule)
	}
	credential, err = s.withRoleRecords(credential)
	return credential, secret, err
}

func (s *Service) ListApplicationCredentials(
	token, userID, name string, inexact ...ListFilter,
) ([]domain.ApplicationCredential, error) {
	credentials, _, err := s.ListApplicationCredentialsPage(token, userID, name, "", inexact...)
	return credentials, err
}

func (s *Service) ListApplicationCredentialsPage(
	token, userID, name, limit string, inexact ...ListFilter,
) ([]domain.ApplicationCredential, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.enforce(session, PolicyRequest{
		Action:     "identity:list_application_credentials",
		PathParams: map[string]string{"user_id": userID},
	}); err != nil {
		return nil, ListPage{}, err
	}
	if err := blockDelegatedApplicationCredentials(session); err != nil {
		return nil, ListPage{}, err
	}
	size, err := parseListLimit(limit)
	if err != nil {
		return nil, ListPage{}, err
	}
	matches := func(credential domain.ApplicationCredential) bool {
		attributes := map[string]any{"name": credential.Name}
		return (name == "" || credential.Name == name) &&
			matchStoredFilters(inexact, attributes, applicationCredentialColumnLength) &&
			matchDeferredFilters(inexact, attributes)
	}
	deferred := hasDeferredFilters(inexact)
	if size != nil && !deferred {
		rows := slices.DeleteFunc(s.credentials.ListAll(), func(credential domain.ApplicationCredential) bool {
			return !matches(credential)
		})
		if len(rows) > *size {
			return nil, ListPage{}, ErrUnexpected
		}
	}
	credentials := slices.DeleteFunc(s.credentials.List(userID, name), func(credential domain.ApplicationCredential) bool {
		return !matches(credential)
	})
	for i, credential := range credentials {
		if credentials[i], err = s.withRoleRecords(credential); err != nil {
			return nil, ListPage{}, err
		}
	}
	if deferred {
		credentials, page := cutPage(credentials, size)
		return credentials, page, nil
	}
	return credentials, ListPage{Limit: size}, nil
}

func (s *Service) GetApplicationCredential(token, userID, id string) (domain.ApplicationCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, credential, err := s.ownedCredential(token, userID, id, "identity:get_application_credential")
	if err != nil {
		return domain.ApplicationCredential{}, err
	}
	return s.withRoleRecords(credential)
}

func (s *Service) withRoleRecords(credential domain.ApplicationCredential) (domain.ApplicationCredential, error) {
	credential.RoleRecords = make([]domain.RoleRecord, 0, len(credential.Roles))
	for _, reference := range credential.Roles {
		role, found := s.resources.GetRole(reference.ID)
		if !found {
			return domain.ApplicationCredential{}, NotFoundError{Kind: "role", ID: reference.ID}
		}
		credential.RoleRecords = append(credential.RoleRecords, role)
	}
	return credential, nil
}

func (s *Service) DeleteApplicationCredential(token, userID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, credential, err := s.ownedCredential(token, userID, id, "identity:delete_application_credential")
	if err != nil && !errors.Is(err, ErrApplicationCredentialNotFound) {
		return err
	}
	if session.restricted() {
		return ErrRestrictedApplicationCredential
	}
	if err != nil {
		return err
	}
	s.credentials.Remove(credential.ID)
	return nil
}

func (s *Service) ownedCredential(
	token, userID, id, action string,
) (session, domain.ApplicationCredential, error) {
	current, err := s.session(token)
	if err != nil {
		return session{}, domain.ApplicationCredential{}, err
	}
	credential, exists := s.credentials.Get(id)
	if exists {
		userID = credential.UserID
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"user_id": userID, "application_credential_id": id},
	}); err != nil {
		return session{}, domain.ApplicationCredential{}, err
	}
	if err := blockDelegatedApplicationCredentials(current); err != nil {
		return session{}, domain.ApplicationCredential{}, err
	}
	if !exists {
		return current, domain.ApplicationCredential{}, ErrApplicationCredentialNotFound
	}
	return current, credential, nil
}

func verifySecret(credential domain.ApplicationCredential, secret string) bool {
	hash, err := hashSecret(secret, credential.SecretSalt)
	return err == nil && subtle.ConstantTimeCompare(hash, credential.SecretHash) == 1
}

func hashSecret(secret string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha512.New, secret, slices.Clone(salt), secretHashRounds, secretHashBytes)
}
