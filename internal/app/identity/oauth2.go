package identity

import (
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type OAuth2AccessToken struct {
	Token     domain.Token
	ExpiresIn int
}

// AuthenticateOAuth2 uses the application credential token path unchanged.
// Keystone reports configured token expiration even when the actual token is
// shortened by its backing application credential's expiration.
func (s *Service) AuthenticateOAuth2(clientID, secret string) (OAuth2AccessToken, error) {
	return s.AuthenticateOAuth2WithReceipt(clientID, secret, "")
}

// AuthenticateOAuth2WithReceipt retains the shared authentication pipeline's
// continuation header while leaving receipt response generation to the caller.
func (s *Service) AuthenticateOAuth2WithReceipt(clientID, secret, receiptID string) (OAuth2AccessToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proof := domain.ApplicationCredentialAuth{ID: clientID, Secret: secret}
	token, err := s.authenticateMethodsLocked(AuthenticationRequest{
		Methods: []string{"application_credential"}, ApplicationCredential: &proof, ReceiptID: receiptID,
	})
	if err != nil {
		return OAuth2AccessToken{}, s.oauth2AuthenticationError(clientID, err)
	}
	return OAuth2AccessToken{Token: token, ExpiresIn: int(s.ttl.Seconds())}, nil
}

// OAuth2 preserves the shared authentication path, but its response descriptions
// distinguish proof failure from disabled owner and project/role context.
func (s *Service) oauth2AuthenticationError(clientID string, err error) error {
	var authentication AuthenticationError
	if errors.As(err, &authentication) {
		return err
	}
	credential, found := s.credentials.Get(clientID)
	if !found {
		return err
	}
	owner, found := s.resources.GetUser(credential.UserID)
	if !found || !owner.Enabled {
		return AuthenticationError{Message: "The request you have made requires authentication."}
	}
	namespace, found := s.resources.GetDomain(owner.DomainID)
	if !found || !namespace.Enabled {
		return AuthenticationError{Message: "The request you have made requires authentication."}
	}
	if errors.Is(err, ErrInvalidCredentials) {
		return AuthenticationError{Message: "Invalid application credential ID or secret"}
	}
	if errors.Is(err, ErrNoProjectAccess) {
		project, found := s.resources.GetProject(credential.ProjectID)
		if !found || !project.Enabled {
			return NotFoundError{Kind: "project", ID: credential.ProjectID}
		}
		projectDomain, found := s.resources.GetDomain(project.DomainID)
		if !found || !projectDomain.Enabled {
			return NotFoundError{Kind: "domain", ID: project.DomainID}
		}
		return AuthenticationError{Message: fmt.Sprintf(
			"User %s has no access to project %s", credential.UserID, credential.ProjectID,
		)}
	}
	return err
}
