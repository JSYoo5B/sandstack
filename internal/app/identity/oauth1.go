package identity

import (
	"errors"
	"fmt"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	OAuth1RequestTokenDuration = 8 * time.Hour
	OAuth1AccessTokenDuration  = 24 * time.Hour
)

var ErrOAuth1MalformedProof = errors.New("OAuth1 proof has invalid protocol parameters")

type AuthenticationError struct{ Message string }

func (e AuthenticationError) Error() string        { return e.Message }
func (e AuthenticationError) Is(target error) bool { return target == ErrInvalidCredentials }

type OAuth1Proof struct {
	ReadError  error
	ConsumerID string
	TokenID    string
	Verifier   string
	Verify     func(clientSecret, tokenSecret string, now time.Time) error
}

type OAuth1Role struct{ ID, Name string }

func (s *Service) CreateOAuth1RequestToken(projectID string, proof OAuth1Proof) (domain.OAuth1RequestToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.resources.GetProject(projectID); !found {
		return domain.OAuth1RequestToken{}, NotFoundError{Kind: "project", ID: projectID}
	}
	consumer, found := s.resources.GetConsumer(proof.ConsumerID)
	if !found {
		return domain.OAuth1RequestToken{}, consumerMissing()
	}
	now := s.oauth1Now()
	if err := verifyOAuth1(proof, consumer.Secret, "", now, "Invalid signature"); err != nil {
		return domain.OAuth1RequestToken{}, err
	}
	id, err := s.newOAuth1Key()
	if err != nil {
		return domain.OAuth1RequestToken{}, err
	}
	secret, err := s.newOAuth1Key()
	if err != nil {
		return domain.OAuth1RequestToken{}, err
	}
	request := domain.OAuth1RequestToken{
		ID: id, Secret: secret, ConsumerID: consumer.ID, ProjectID: projectID,
		ExpiresAt: now.Add(OAuth1RequestTokenDuration),
	}
	if !s.resources.CreateOAuth1RequestToken(request) {
		return domain.OAuth1RequestToken{}, ErrUnexpected
	}
	return request, nil
}

func (s *Service) AuthorizeOAuth1RequestToken(
	token, id string, roles []OAuth1Role, check func() error,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.session(token)
	if err != nil {
		return "", err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:authorize_request_token"}); err != nil {
		return "", err
	}
	if check != nil {
		if err := check(); err != nil {
			return "", err
		}
	}
	if current.delegated() {
		return "", RefusedError{Message: "Cannot authorize a request token with a token issued via delegation."}
	}
	request, found := s.resources.GetOAuth1RequestToken(id)
	if !found {
		return "", oauth1RequestMissing()
	}
	if s.oauth1Now().After(request.ExpiresAt) {
		return "", AuthenticationError{Message: "Request token is expired"}
	}
	roleIDs, err := s.oauth1RoleIDs(roles)
	if err != nil {
		return "", err
	}
	granted := s.resources.AssignmentGraph().ProjectRoleIDs(current.user.ID, request.ProjectID)
	for _, roleID := range roleIDs {
		if !slices.Contains(granted, roleID) {
			return "", AuthenticationError{Message: "authorizing user does not have role required"}
		}
	}
	verifier, err := s.newOAuth1Verifier()
	if err != nil {
		return "", err
	}
	request.UserID, request.RoleIDs, request.Verifier = current.user.ID, roleIDs, verifier
	if !s.resources.UpdateOAuth1RequestToken(request) {
		return "", oauth1RequestMissing()
	}
	return verifier, nil
}

func (s *Service) CreateOAuth1AccessToken(proof OAuth1Proof) (domain.OAuth1AccessToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	request, found := s.resources.GetOAuth1RequestToken(proof.TokenID)
	if !found {
		return domain.OAuth1AccessToken{}, oauth1RequestMissing()
	}
	now := s.oauth1Now()
	if now.After(request.ExpiresAt) {
		return domain.OAuth1AccessToken{}, AuthenticationError{Message: "Request token is expired"}
	}
	consumer, consumerFound := s.resources.GetConsumer(proof.ConsumerID)
	verification := verifyOAuth1(proof, consumer.Secret, request.Secret, now, "Invalid signature")
	// Protocol errors are serialized before validator client/token binding errors.
	if errors.Is(verification, ErrValidation) {
		return domain.OAuth1AccessToken{}, verification
	}
	if !consumerFound {
		return domain.OAuth1AccessToken{}, AuthenticationError{Message: "Provided consumer does not exist."}
	}
	if request.ConsumerID != proof.ConsumerID {
		return domain.OAuth1AccessToken{}, AuthenticationError{
			Message: "Provided consumer key does not match stored consumer key.",
		}
	}
	if request.Verifier != proof.Verifier {
		return domain.OAuth1AccessToken{}, AuthenticationError{Message: "Provided verifier does not match stored verifier"}
	}
	if verification != nil {
		return domain.OAuth1AccessToken{}, verification
	}
	if request.UserID == "" {
		return domain.OAuth1AccessToken{}, AuthenticationError{Message: "Request Token does not have an authorizing user id."}
	}
	id, err := s.newOAuth1Key()
	if err != nil {
		return domain.OAuth1AccessToken{}, err
	}
	secret, err := s.newOAuth1Key()
	if err != nil {
		return domain.OAuth1AccessToken{}, err
	}
	access, exchanged := s.resources.ExchangeOAuth1RequestToken(request.ID, domain.OAuth1AccessToken{
		ID: id, Secret: secret, ExpiresAt: now.Add(OAuth1AccessTokenDuration),
	})
	if !exchanged {
		if _, exists := s.resources.GetOAuth1RequestToken(request.ID); exists {
			return domain.OAuth1AccessToken{}, ErrUnexpected
		}
		return domain.OAuth1AccessToken{}, oauth1RequestMissing()
	}
	return access, nil
}

func (s *Service) oauth1RoleIDs(selectors []OAuth1Role) ([]string, error) {
	ids := []string{}
	for _, selector := range selectors {
		id := selector.ID
		if id == "" {
			matches := []domain.RoleRecord{}
			for _, role := range s.resources.ListRoles() {
				if role.Name == selector.Name {
					matches = append(matches, role)
				}
			}
			switch len(matches) {
			case 0:
				return nil, MissingError{Message: "Role " + selector.Name + " is not defined"}
			case 1:
				id = matches[0].ID
			default:
				return nil, ValidationError{Message: fmt.Sprintf(
					"There are multiple role entities named '%s'. "+
						"Please use ID instead of names to resolve the ambiguity.", selector.Name)}
			}
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *Service) oauth1Now() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func verifyOAuth1(proof OAuth1Proof, clientSecret, tokenSecret string, now time.Time, message string) error {
	if proof.Verify == nil {
		return AuthenticationError{Message: message}
	}
	return proof.Verify(clientSecret, tokenSecret, now)
}

func oauth1RequestMissing() error { return MissingError{Message: "Request token not found"} }
func oauth1AccessMissing() error  { return MissingError{Message: "Access token not found"} }
