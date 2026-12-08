package identity

import (
	"errors"
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// AuthenticationRequest contains ordered proofs for one token request. Each
// proof's scope is the common scope parsed by the API. A receipt supplies only
// successful method names, never a user identity, scope or credential binding.
type AuthenticationRequest struct {
	Methods                      []string
	Password                     *domain.Credentials
	Token                        *domain.TokenAuth
	ApplicationCredential        *domain.ApplicationCredentialAuth
	ApplicationCredentialContext *ApplicationCredentialContext
	OAuth1                       *OAuth1Proof
	OAuth1Scope                  *domain.Scope
	Scope                        *domain.Scope
	ReceiptID                    string
}

// ApplicationCredentialContext preserves an unlisted identity payload's raw ID.
// It is consulted only when receipt methods require a credential binding; its
// secret is never authenticated and it does not select the token's scope.
type ApplicationCredentialContext struct {
	ID                    any
	IDPresent             bool
	InvalidPayloadMessage string
}

type authenticationProof struct {
	userID        string
	methods       []string
	credential    *domain.ApplicationCredential
	token         *session
	projectID     string
	accessTokenID string
}

// AuthenticateMethods validates all proofs before issuing once. MFA failure
// returns InsufficientAuthMethodsError; the HTTP caller decides whether to
// create an auth receipt or apply another endpoint's error representation.
func (s *Service) AuthenticateMethods(request AuthenticationRequest) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticateMethodsLocked(request)
}

func (s *Service) authenticateMethodsLocked(request AuthenticationRequest) (domain.Token, error) {
	methods := []string{}
	for _, method := range request.Methods {
		if !slices.Contains(methods, method) {
			methods = append(methods, method)
		}
	}
	// Native AuthInfo requires every listed payload before checking whether a
	// method is loaded, and resolves scope before authenticating any proof.
	for _, method := range methods {
		missing := (method == "password" && request.Password == nil) ||
			(method == "token" && request.Token == nil) ||
			(method == "application_credential" && request.ApplicationCredential == nil) ||
			(method == "oauth1" && request.OAuth1 == nil)
		if missing {
			return domain.Token{}, ValidationError{Message: fmt.Sprintf(
				"Expecting to find %s in identity. The server could not comply with the request since it is "+
					"either malformed or otherwise incorrect. The client is assumed to be in error.", method)}
		}
	}
	for _, method := range methods {
		if !slices.Contains([]string{"password", "token", "application_credential", "oauth1"}, method) {
			return domain.Token{}, AuthenticationError{Message: "Attempted to authenticate with an unsupported method."}
		}
	}
	requestedScope := authenticationScope(request, methods)
	unavailable := ErrInvalidCredentials
	if len(methods) == 1 && methods[0] == "token" {
		unavailable = ErrNoProjectAccess
	}
	scope, err := s.lookupScope(requestedScope, unavailable)
	if err != nil {
		return domain.Token{}, err
	}
	if slices.Contains(methods, "application_credential") {
		credential, _, err := s.lookupAuthenticationCredential(*request.ApplicationCredential)
		if err != nil {
			return domain.Token{}, err
		}
		scope = domain.TokenRecord{ProjectID: credential.ProjectID}
	}
	context := authenticationProof{}
	for _, method := range methods {
		var proof authenticationProof
		switch method {
		case "password":
			proof, err = s.preparePasswordAuthentication(*request.Password)
		case "token":
			proof, err = s.prepareTokenAuthentication(*request.Token)
		case "application_credential":
			proof, err = s.prepareApplicationCredentialAuthentication(*request.ApplicationCredential)
		case "oauth1":
			proof, err = s.prepareOAuth1Authentication(*request.OAuth1)
		}
		if err != nil {
			return domain.Token{}, err
		}
		if err := context.merge(proof); err != nil {
			return domain.Token{}, err
		}
	}
	if context.userID == "" {
		return domain.Token{}, AuthenticationError{Message: "User not found by auth plugin; authentication failed"}
	}
	if context.accessTokenID != "" {
		// OAuth1 replaces requested scope only after its proof has succeeded.
		scope = domain.TokenRecord{ProjectID: context.projectID, AccessTokenID: context.accessTokenID}
	} else if context.credential == nil && !requestedScope.Requested() {
		user, found := s.resources.GetUser(context.userID)
		if !found {
			return domain.Token{}, ErrInvalidCredentials
		}
		scope = s.defaultScope(user)
	}
	if request.ReceiptID != "" {
		receipt, err := s.validateAuthReceipt(request.ReceiptID, context.userID)
		if err != nil {
			return domain.Token{}, err
		}
		context.methods = unionAuthenticationMethods(context.methods, receipt.Methods)
	}
	var recoveredCredential *ApplicationCredentialContext
	if slices.Contains(context.methods, "application_credential") && context.credential == nil {
		recoveredCredential = request.ApplicationCredentialContext
		if recoveredCredential == nil {
			return domain.Token{}, ErrUnexpected
		}
		if recoveredCredential.InvalidPayloadMessage != "" {
			return domain.Token{}, ValidationError{Message: recoveredCredential.InvalidPayloadMessage}
		}
		if !recoveredCredential.IDPresent {
			return domain.Token{}, ErrUnexpected
		}
	}
	if err := s.checkUserMFA(context.userID, context.methods); err != nil {
		return domain.Token{}, err
	}
	if recoveredCredential != nil && recoveredCredential.ID != nil {
		// Native issuance hydrates a recovered ID only after MFA succeeds.
		// A null ID supplies context but deliberately creates no binding.
		id, isString := recoveredCredential.ID.(string)
		if !isString {
			return domain.Token{}, ErrUnexpected
		}
		credential, found := s.credentials.Get(id)
		if !found {
			return domain.Token{}, NotFoundError{Kind: "Application Credential", ID: id}
		}
		context.credential = &credential
	}
	token, err := s.issueScoped(issuance{
		userID: context.userID, methods: context.methods, scope: scope,
		credential: context.credential, proof: context.token,
	})
	if context.accessTokenID != "" && errors.Is(err, ErrNoProjectAccess) {
		return domain.Token{}, AuthenticationError{Message: fmt.Sprintf(
			"User %s has no access to project %s", context.userID, context.projectID)}
	}
	return token, err
}

func authenticationScope(request AuthenticationRequest, methods []string) domain.Scope {
	if request.Scope != nil {
		return *request.Scope
	}
	for _, method := range methods {
		switch method {
		case "password":
			return request.Password.Scope
		case "token":
			return request.Token.Scope
		case "oauth1":
			if request.OAuth1Scope != nil {
				return *request.OAuth1Scope
			}
		}
	}
	return domain.Scope{}
}

func (context *authenticationProof) merge(proof authenticationProof) error {
	for _, attribute := range []struct{ name, current, incoming string }{
		{"user_id", context.userID, proof.userID},
		{"project_id", context.projectID, proof.projectID},
		{"access_token_id", context.accessTokenID, proof.accessTokenID},
	} {
		if attribute.current != "" && attribute.incoming != "" && attribute.current != attribute.incoming {
			return AuthenticationError{Message: fmt.Sprintf(
				"Unable to reconcile identity attribute %s as it has conflicting values %s and %s",
				attribute.name, attribute.incoming, attribute.current)}
		}
	}
	if proof.userID != "" {
		context.userID = proof.userID
	}
	if proof.projectID != "" {
		context.projectID = proof.projectID
	}
	if proof.accessTokenID != "" {
		context.accessTokenID = proof.accessTokenID
	}
	if proof.credential != nil {
		context.credential = proof.credential
	}
	if proof.token != nil {
		context.token = proof.token
	}
	context.methods = unionAuthenticationMethods(context.methods, proof.methods)
	return nil
}

func unionAuthenticationMethods(current, incoming []string) []string {
	for _, method := range incoming {
		if !slices.Contains(current, method) {
			current = append(current, method)
		}
	}
	return current
}
