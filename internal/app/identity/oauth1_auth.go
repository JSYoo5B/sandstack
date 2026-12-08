package identity

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const oauth1ScopedProofAction = "Using OAuth-scoped token to create another token. " +
	"Create a new OAuth-scoped token instead"

func (s *Service) AuthenticateOAuth1(proof OAuth1Proof, scope domain.Scope) (domain.Token, error) {
	return s.AuthenticateMethods(AuthenticationRequest{
		Methods: []string{"oauth1"}, OAuth1: &proof, OAuth1Scope: &scope,
	})
}

func (s *Service) prepareOAuth1Authentication(proof OAuth1Proof) (authenticationProof, error) {
	if proof.ReadError != nil {
		return authenticationProof{}, proof.ReadError
	}
	if proof.TokenID == "" {
		return authenticationProof{}, ValidationError{Message: "Expecting to find oauth_token in request. " +
			"The server could not comply with the request since it is either malformed or otherwise " +
			"incorrect. The client is assumed to be in error."}
	}
	access, found := s.resources.GetOAuth1AccessToken(proof.TokenID)
	if !found {
		return authenticationProof{}, oauth1AccessMissing()
	}
	now := s.oauth1Now()
	if now.After(access.ExpiresAt) {
		return authenticationProof{}, AuthenticationError{Message: "Access token is expired"}
	}
	consumer, consumerFound := s.resources.GetConsumer(proof.ConsumerID)
	verification := verifyOAuth1(proof, consumer.Secret, access.Secret, now, "Could not validate the access token")
	if errors.Is(verification, ErrOAuth1MalformedProof) {
		return authenticationProof{}, verification
	}
	// OAuthlib's protected-resource path reads its unimplemented dummy client on
	// an unknown consumer; unlike access exchange, the auth plugin does not catch it.
	if !consumerFound {
		return authenticationProof{}, ErrUnexpected
	}
	if verification != nil {
		return authenticationProof{}, verification
	}
	// validate_access_token deliberately does not check consumer binding.
	return authenticationProof{
		userID: access.UserID, methods: []string{"oauth1"},
		projectID: access.ProjectID, accessTokenID: access.ID,
	}, nil
}
