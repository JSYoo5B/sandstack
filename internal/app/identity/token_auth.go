package identity

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ErrDelegatedToken = errors.New("delegated identity token cannot be used for token authentication")

func (s *Service) Authenticate(credentials domain.Credentials) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, err := s.lookupScope(credentials.Scope, ErrInvalidCredentials)
	if err != nil {
		return domain.Token{}, err
	}
	user, found := s.lookupUser(credentials.User)
	if !found || !passwordMatches(user, credentials.Password) || !user.Enabled {
		return domain.Token{}, ErrInvalidCredentials
	}
	if !credentials.Scope.Requested() {
		scope = s.defaultScope(user)
	}
	return s.issueScoped(issuance{userID: user.ID, methods: []string{"password"}, scope: scope})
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
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, err := s.lookupScope(auth.Scope, ErrNoProjectAccess)
	if err != nil {
		return domain.Token{}, err
	}
	proof, err := s.subject(auth.ID, false)
	if err != nil {
		return domain.Token{}, err
	}
	if proof.oauth1 != nil {
		return domain.Token{}, forbiddenAction(oauth1ScopedProofAction)
	}
	if proof.trust != nil {
		return domain.Token{}, forbiddenAction(trustScopedProofAction)
	}
	if proof.credential != nil {
		return domain.Token{}, ErrDelegatedToken
	}
	if !auth.Scope.Requested() {
		scope = s.defaultScope(proof.user)
	}
	methods := []string{"token"}
	for _, method := range proof.record.Methods {
		if !slices.Contains(methods, method) {
			methods = append(methods, method)
		}
	}
	return s.issueScoped(issuance{userID: proof.user.ID, methods: methods, scope: scope, proof: &proof})
}

func (s *Service) AuthenticateApplicationCredential(auth domain.ApplicationCredentialAuth) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticateApplicationCredentialLocked(auth)
}

// authenticateApplicationCredentialLocked requires the service mutex.
func (s *Service) authenticateApplicationCredentialLocked(auth domain.ApplicationCredentialAuth) (domain.Token, error) {
	var credential domain.ApplicationCredential
	var owner domain.UserRecord
	if auth.ID != "" {
		var exists bool
		credential, exists = s.credentials.Get(auth.ID)
		if !exists {
			return domain.Token{}, ErrApplicationCredentialNotFound
		}
		if owner, exists = s.lookupUser(domain.Selector{ID: credential.UserID}); !exists {
			return domain.Token{}, ErrInvalidCredentials
		}
	} else {
		var found bool
		if owner, found = s.lookupUser(auth.User); !found {
			return domain.Token{}, ErrInvalidCredentials
		}
		named := s.credentials.List(owner.ID, auth.Name)
		if len(named) != 1 {
			return domain.Token{}, ErrInvalidCredentials
		}
		credential = named[0]
	}
	if !owner.Enabled || auth.Secret == "" || !verifySecret(credential, auth.Secret) ||
		(credential.ExpiresAt != nil && !s.now().Before(*credential.ExpiresAt)) {
		return domain.Token{}, ErrInvalidCredentials
	}
	return s.issue(issuance{
		userID:     owner.ID,
		methods:    []string{"application_credential"},
		scope:      domain.TokenRecord{ProjectID: credential.ProjectID},
		credential: &credential,
	})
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
	if len(s.resources.AssignmentGraph().ProjectRoleIDs(user.ID, project.ID)) == 0 {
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
