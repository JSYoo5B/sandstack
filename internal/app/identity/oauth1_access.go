package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const oauth1DelegatedManagement = "Cannot manage OAuth access tokens with a token issued via delegation."

func (s *Service) ListOAuth1AccessTokens(token, userID string) ([]domain.OAuth1AccessToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeOAuth1Access(token, userID, "identity:list_access_tokens", true); err != nil {
		return nil, err
	}
	records := s.resources.ListOAuth1AccessTokens(userID)
	for i := range records {
		records[i] = records[i].WithoutSecret()
	}
	return records, nil
}

func (s *Service) GetOAuth1AccessToken(token, userID, id string) (domain.OAuth1AccessToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeOAuth1Access(token, userID, "identity:get_access_token", true); err != nil {
		return domain.OAuth1AccessToken{}, err
	}
	access, found := s.resources.GetOAuth1AccessToken(id)
	if !found {
		return domain.OAuth1AccessToken{}, oauth1AccessMissing()
	}
	if access.UserID != userID {
		return domain.OAuth1AccessToken{}, oauth1WrongOwnerMissing()
	}
	return access.WithoutSecret(), nil
}

func (s *Service) DeleteOAuth1AccessToken(token, userID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeOAuth1Access(token, userID, "identity:ec2_delete_credential", true); err != nil {
		return err
	}
	access, found := s.resources.GetOAuth1AccessToken(id)
	if !found {
		return oauth1AccessMissing()
	}
	if access.UserID != userID {
		return AuthenticationError{Message: "User IDs do not match"}
	}
	if !s.resources.DeleteOAuth1AccessToken(id) {
		return oauth1AccessMissing()
	}
	return nil
}

func (s *Service) ListOAuth1AccessTokenRoles(token, userID, id string) ([]domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeOAuth1Access(token, userID, "identity:list_access_token_roles", false); err != nil {
		return nil, err
	}
	access, found := s.resources.GetOAuth1AccessToken(id)
	if !found {
		return nil, oauth1AccessMissing()
	}
	if access.UserID != userID {
		return nil, oauth1WrongOwnerMissing()
	}
	roles := make([]domain.RoleRecord, 0, len(access.RoleIDs))
	for _, roleID := range access.RoleIDs {
		role, found := s.resources.GetRole(roleID)
		if !found {
			return nil, NotFoundError{Kind: "role", ID: roleID}
		}
		roles = append(roles, role)
	}
	return roles, nil
}

func (s *Service) GetOAuth1AccessTokenRole(token, userID, id, roleID string) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeOAuth1Access(token, userID, "identity:get_access_token_role", false); err != nil {
		return domain.RoleRecord{}, err
	}
	access, found := s.resources.GetOAuth1AccessToken(id)
	if !found {
		return domain.RoleRecord{}, oauth1AccessMissing()
	}
	if access.UserID != userID {
		return domain.RoleRecord{}, AuthenticationError{Message: "User IDs do not match"}
	}
	if slices.Contains(access.RoleIDs, roleID) {
		if role, found := s.resources.GetRole(roleID); found {
			return role, nil
		}
	}
	return domain.RoleRecord{}, NotFoundError{Kind: "role", ID: roleID}
}

func (s *Service) authorizeOAuth1Access(token, userID, action string, blockDelegated bool) error {
	current, err := s.session(token)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action: action, PathParams: map[string]string{"user_id": userID},
	}); err != nil {
		return err
	}
	if blockDelegated && current.delegated() {
		return RefusedError{Message: oauth1DelegatedManagement}
	}
	return nil
}

func oauth1WrongOwnerMissing() error { return MissingError{Message: "Could not find: %(target)s."} }
