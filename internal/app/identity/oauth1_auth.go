package identity

import (
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const oauth1ScopedProofAction = "Using OAuth-scoped token to create another token. " +
	"Create a new OAuth-scoped token instead"

func (s *Service) AuthenticateOAuth1(proof OAuth1Proof, scope domain.Scope) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// AuthInfo validates requested scope before the plugin, then replaces it with
	// the access token's project after successful OAuth authentication.
	if _, err := s.lookupScope(scope, ErrInvalidCredentials); err != nil {
		return domain.Token{}, err
	}
	if proof.ReadError != nil {
		return domain.Token{}, proof.ReadError
	}
	if proof.TokenID == "" {
		return domain.Token{}, ValidationError{Message: "Expecting to find oauth_token in request. " +
			"The server could not comply with the request since it is either malformed or otherwise " +
			"incorrect. The client is assumed to be in error."}
	}
	access, found := s.resources.GetOAuth1AccessToken(proof.TokenID)
	if !found {
		return domain.Token{}, oauth1AccessMissing()
	}
	now := s.oauth1Now()
	if now.After(access.ExpiresAt) {
		return domain.Token{}, AuthenticationError{Message: "Access token is expired"}
	}
	consumer, consumerFound := s.resources.GetConsumer(proof.ConsumerID)
	verification := verifyOAuth1(proof, consumer.Secret, access.Secret, now, "Could not validate the access token")
	if errors.Is(verification, ErrOAuth1MalformedProof) {
		return domain.Token{}, verification
	}
	// OAuthlib's protected-resource path reads its unimplemented dummy client on
	// an unknown consumer; unlike access exchange, the auth plugin does not catch it.
	if !consumerFound {
		return domain.Token{}, ErrUnexpected
	}
	if verification != nil {
		return domain.Token{}, verification
	}
	// validate_access_token deliberately does not check consumer binding.
	token, err := s.issue(issuance{
		userID: access.UserID, methods: []string{"oauth1"},
		scope: domain.TokenRecord{ProjectID: access.ProjectID, AccessTokenID: access.ID},
	})
	if errors.Is(err, ErrNoProjectAccess) {
		return domain.Token{}, AuthenticationError{Message: fmt.Sprintf(
			"User %s has no access to project %s", access.UserID, access.ProjectID)}
	}
	return token, err
}
