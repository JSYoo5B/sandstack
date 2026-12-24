package identity

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ErrDelegatedToken = errors.New("delegated identity token cannot be used for token authentication")

const systemScopedProofAction = "Using a system-scoped token to create a project-scoped or domain-scoped token " +
	"is not allowed."

func (s *Service) Authenticate(credentials domain.Credentials) (domain.Token, error) {
	return s.AuthenticateMethods(AuthenticationRequest{Methods: []string{"password"}, Password: &credentials})
}

func (s *Service) preparePasswordAuthentication(credentials domain.Credentials) (authenticationProof, error) {
	user, found := s.lookupUser(credentials.User)
	if !found || !passwordMatches(user, credentials.Password) || !user.Enabled {
		return authenticationProof{}, ErrInvalidCredentials
	}
	return authenticationProof{userID: user.ID, methods: []string{"password"}}, nil
}

func (s *Service) issueScoped(request issuance) (domain.Token, error) {
	if request.scope.TrustID == "" {
		return s.issue(request)
	}
	trust, found := s.resources.GetTrust(request.scope.TrustID)
	if !found {
		return domain.Token{}, ErrInvalidCredentials
	}
	request.trust = &trust
	token, err := s.issue(request)
	if err != nil {
		return domain.Token{}, err
	}
	s.consumeTrust(trust)
	return token, nil
}

func (s *Service) AuthenticateToken(auth domain.TokenAuth) (domain.Token, error) {
	return s.AuthenticateMethods(AuthenticationRequest{Methods: []string{"token"}, Token: &auth})
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/token.py#L35-L107
func (s *Service) prepareTokenAuthentication(auth domain.TokenAuth, scope domain.Scope) (authenticationProof, error) {
	proof, err := s.subject(auth.ID, false)
	if err != nil {
		return authenticationProof{}, err
	}
	if !accessRulesSupported(proof, "") {
		return authenticationProof{}, ErrSubjectTokenNotFound
	}
	if proof.record.Federation != nil {
		return s.prepareFederatedRescope(proof)
	}
	if proof.oauth1 != nil {
		return authenticationProof{}, forbiddenAction(oauth1ScopedProofAction)
	}
	if proof.trust != nil {
		return authenticationProof{}, forbiddenAction(trustScopedProofAction)
	}
	if proof.record.System && (scope.Project != (domain.Selector{}) || scope.Domain != (domain.Selector{})) {
		return authenticationProof{}, forbiddenAction(systemScopedProofAction)
	}
	if proof.credential != nil || proof.delegatedMethod() {
		return authenticationProof{}, ErrDelegatedToken
	}
	return tokenProof(proof), nil
}

func tokenProof(proof session) authenticationProof {
	methods := []string{"token"}
	for _, method := range proof.record.Methods {
		if !slices.Contains(methods, method) {
			methods = append(methods, method)
		}
	}
	return authenticationProof{userID: proof.user.ID, methods: methods, token: &proof}
}

func (s *Service) AuthenticateApplicationCredential(auth domain.ApplicationCredentialAuth) (domain.Token, error) {
	return s.AuthenticateMethods(AuthenticationRequest{
		Methods: []string{"application_credential"}, ApplicationCredential: &auth,
	})
}

func (s *Service) lookupAuthenticationCredential(auth domain.ApplicationCredentialAuth) (
	domain.ApplicationCredential, domain.UserRecord, error,
) {
	var credential domain.ApplicationCredential
	var owner domain.UserRecord
	if auth.ID != "" {
		var exists bool
		credential, exists = s.credentials.Get(auth.ID)
		if !exists {
			return domain.ApplicationCredential{}, domain.UserRecord{}, ErrApplicationCredentialNotFound
		}
		if owner, exists = s.lookupUser(domain.Selector{ID: credential.UserID}); !exists {
			return domain.ApplicationCredential{}, domain.UserRecord{}, ErrInvalidCredentials
		}
	} else {
		var found bool
		if owner, found = s.lookupUser(auth.User); !found {
			return domain.ApplicationCredential{}, domain.UserRecord{}, s.missingCredentialOwner(auth)
		}
		named := s.credentials.List(owner.ID, auth.Name)
		if len(named) != 1 {
			return domain.ApplicationCredential{}, domain.UserRecord{}, ErrInvalidCredentials
		}
		credential = named[0]
	}
	// Keystone resolves every role of the credential before it checks the secret.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/core.py#L104-L123
	if _, err := s.withRoleRecords(credential); err != nil {
		return domain.ApplicationCredential{}, domain.UserRecord{}, err
	}
	return credential, owner, nil
}

// Only the credential's user name lookup lets Keystone's own 404 through.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L247-L270
func (s *Service) missingCredentialOwner(auth domain.ApplicationCredentialAuth) error {
	selector := auth.User
	if selector.ID != "" {
		return ErrInvalidCredentials
	}
	if namespace, found := s.lookupDomain(selector.DomainID, selector.DomainName); !found || !namespace.Enabled {
		return ErrInvalidCredentials
	}
	if auth.UserNameMissing {
		return ErrUnexpected
	}
	return NotFoundError{Kind: "user", ID: selector.Name}
}

func (s *Service) prepareApplicationCredentialAuthentication(
	auth domain.ApplicationCredentialAuth,
) (authenticationProof, error) {
	named := auth.ID == "" && auth.NamedUser != (domain.Selector{})
	if named {
		// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/core.py#L228-L262
		if user, found := s.lookupUser(auth.NamedUser); !found || !user.Enabled {
			return authenticationProof{}, ErrInvalidCredentials
		}
		auth.User = auth.NamedUser
	}
	credential, owner, err := s.lookupAuthenticationCredential(auth)
	if named && errors.Is(err, ErrInvalidCredentials) {
		// Keystone takes the first of the user's credentials without a check.
		return authenticationProof{}, ErrUnexpected
	}
	if err != nil {
		return authenticationProof{}, err
	}
	if !owner.Enabled || auth.Secret == "" || !verifySecret(credential, auth.Secret) ||
		(credential.ExpiresAt != nil && !s.now().Before(*credential.ExpiresAt)) {
		return authenticationProof{}, ErrInvalidCredentials
	}
	return authenticationProof{
		userID: owner.ID, methods: []string{"application_credential"}, credential: &credential,
	}, nil
}

func (s *Service) lookupScope(scope domain.Scope, unavailable error) (domain.TokenRecord, error) {
	switch {
	case scope.System:
		return domain.TokenRecord{System: true}, nil
	case scope.TrustID != "":
		trust, err := s.trustScope(scope.TrustID)
		if errors.Is(err, ErrInvalidCredentials) {
			return domain.TokenRecord{}, unavailable
		}
		if err != nil {
			return domain.TokenRecord{}, err
		}
		return domain.TokenRecord{TrustID: trust.ID, ProjectID: trust.ProjectID}, nil
	case scope.Domain != (domain.Selector{}):
		found, ok := s.lookupDomain(scope.Domain.ID, scope.Domain.Name)
		if !ok || !found.Enabled {
			return domain.TokenRecord{}, unavailable
		}
		return domain.TokenRecord{DomainID: found.ID}, nil
	case scope.Project != (domain.Selector{}):
		project, ok := s.lookupProject(scope.Project)
		if !ok || !project.Enabled {
			return domain.TokenRecord{}, unavailable
		}
		return domain.TokenRecord{ProjectID: project.ID}, nil
	}
	return domain.TokenRecord{}, nil
}

func (s *Service) defaultScope(user domain.UserRecord) domain.TokenRecord {
	if user.DefaultProjectID == "" {
		return domain.TokenRecord{}
	}
	project, found := s.resources.GetProject(user.DefaultProjectID)
	if !found || project.IsDomain || !project.Enabled {
		return domain.TokenRecord{}
	}
	if projectDomain, found := s.resources.GetDomain(project.DomainID); !found || !projectDomain.Enabled {
		return domain.TokenRecord{}
	}
	if len(s.assignmentGraph().ProjectRoleIDs(user.ID, project.ID)) == 0 {
		return domain.TokenRecord{}
	}
	return domain.TokenRecord{ProjectID: project.ID}
}

func (s *Service) lookupUser(selector domain.Selector) (domain.UserRecord, bool) {
	if selector.ID != "" {
		if selector.Name != "" || selector.DomainID != "" || selector.DomainName != "" {
			return domain.UserRecord{}, false
		}
		user, found := s.resources.GetUser(selector.ID)
		if !found {
			return domain.UserRecord{}, false
		}
		userDomain, found := s.resources.GetDomain(user.DomainID)
		return user, found && userDomain.Enabled
	}
	if selector.Name == "" || (selector.DomainID != "") == (selector.DomainName != "") {
		return domain.UserRecord{}, false
	}
	namespace, found := s.lookupDomain(selector.DomainID, selector.DomainName)
	if !found || !namespace.Enabled {
		return domain.UserRecord{}, false
	}
	return s.resources.FindUser(namespace.ID, selector.Name)
}

func (s *Service) lookupProject(selector domain.Selector) (domain.ProjectRecord, bool) {
	if selector.ID != "" {
		if selector.Name != "" || selector.DomainID != "" || selector.DomainName != "" {
			return domain.ProjectRecord{}, false
		}
		project, found := s.resources.GetProject(selector.ID)
		if !found || project.IsDomain {
			return domain.ProjectRecord{}, false
		}
		projectDomain, found := s.resources.GetDomain(project.DomainID)
		return project, found && projectDomain.Enabled
	}
	if selector.Name == "" || (selector.DomainID != "") == (selector.DomainName != "") {
		return domain.ProjectRecord{}, false
	}
	namespace, found := s.lookupDomain(selector.DomainID, selector.DomainName)
	if !found || !namespace.Enabled {
		return domain.ProjectRecord{}, false
	}
	return s.resources.FindProject(namespace.ID, selector.Name)
}

func (s *Service) lookupDomain(id, name string) (domain.DomainRecord, bool) {
	if name != "" {
		return s.resources.FindDomain(name)
	}
	if id == "" {
		return domain.DomainRecord{}, false
	}
	return s.resources.GetDomain(id)
}
