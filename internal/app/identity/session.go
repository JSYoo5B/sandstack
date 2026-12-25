package identity

import (
	"encoding/base64"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type SubjectTokenError struct {
	Message      string
	TokenMissing bool
	TrustMissing bool
}

func (e SubjectTokenError) Error() string {
	return e.Message
}

type session struct {
	record        domain.TokenRecord
	user          domain.UserRecord
	userDomain    domain.DomainRecord
	project       *domain.ProjectRecord
	projectDomain *domain.DomainRecord
	domain        *domain.DomainRecord
	roles         []domain.Role
	credential    *domain.ApplicationCredential
	trust         *domain.TrustRecord
	trustRoles    []domain.RoleRecord
	fullRoles     []domain.RoleRecord
	trustProject  *domain.ProjectRecord
	trustee       domain.UserRecord
	oauth1        *domain.OAuth1AccessToken
}

var primaryAuthMethods = []string{
	"external", "kerberos", "mapped", "openid", "password", "saml2", "token", "totp", "x509",
}

func (c session) delegatedMethod() bool {
	if len(c.record.Methods) == 0 {
		return true
	}
	for _, method := range c.record.Methods {
		if !slices.Contains(primaryAuthMethods, method) {
			return true
		}
	}
	return false
}

func (c session) delegated() bool {
	return c.trust != nil || c.delegatedMethod()
}

func (c session) userID() string {
	return c.user.ID
}

func (c session) projectID() string {
	if c.project == nil {
		return ""
	}
	return c.project.ID
}

func (c session) hasRole(name string) bool {
	return slices.ContainsFunc(c.roles, func(role domain.Role) bool { return role.Name == name })
}

func (c session) restricted() bool {
	return c.credential != nil && c.credential.Restricted()
}

func (s *Service) session(token string) (session, error) {
	token, allowExpired := strings.CutSuffix(token, allowExpiredMark)
	window := time.Duration(0)
	if allowExpired {
		window = domain.AllowExpiredTokenWindow
	}
	record, valid := s.store.Lookup(token, s.now(), window)
	if !valid {
		return session{}, ErrInvalidToken
	}
	current, err := s.resolve(record)
	if err != nil {
		return session{}, ErrInvalidToken
	}
	return current, nil
}

func (s *Service) subject(subjectID string, allowExpired bool) (session, error) {
	if subjectID == "" {
		return session{}, ErrEmptySubjectToken
	}
	expiryWindow := time.Duration(0)
	if allowExpired {
		expiryWindow = domain.AllowExpiredTokenWindow
	}
	record, exists := s.store.Lookup(subjectID, s.now(), expiryWindow)
	if !exists {
		if !hasIssuedShape(subjectID) {
			return session{}, ErrUnrecognizedSubjectToken
		}
		return session{}, ErrSubjectTokenNotFound
	}
	return s.resolve(record)
}

const (
	issuedTokenBytes = 16
	tokenPrefix      = "gAAAAA"
)

func hasIssuedShape(value string) bool {
	entropy, sequence, found := strings.Cut(value, ".")
	entropy, prefixed := strings.CutPrefix(entropy, tokenPrefix)
	if !found || !prefixed {
		return false
	}
	if _, err := strconv.ParseUint(sequence, 10, 64); err != nil {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(entropy)
	return err == nil && len(decoded) == issuedTokenBytes
}

// resolve reads a stored token. Using a token of a disabled user revokes the
// user's tokens, so enabling the user again does not revive it.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L215-L249
func (s *Service) resolve(record domain.TokenRecord) (session, error) {
	current, err := s.hydrate(record)
	if err != nil {
		return session{}, err
	}
	if !s.ownerEnabled(record) {
		s.store.RemoveUser(record.UserID)
		s.emitRevocation(domain.RevocationEvent{UserID: &record.UserID})
		return session{}, tokenMissing(record)
	}
	return current, nil
}

func (s *Service) ownerEnabled(record domain.TokenRecord) bool {
	user, found := s.resources.GetUser(record.UserID)
	return found && user.Enabled
}

func tokenMissing(record domain.TokenRecord) SubjectTokenError {
	return SubjectTokenError{Message: "Could not find token: " + record.ID + ".", TokenMissing: true}
}

func (s *Service) hydrate(record domain.TokenRecord) (session, error) {
	current := session{record: record}
	if record.ProjectID != "" {
		project, found := s.resources.GetProject(record.ProjectID)
		if !found {
			return session{}, SubjectTokenError{Message: "Could not find project: " + record.ProjectID + "."}
		}
		if !project.Enabled {
			return session{}, SubjectTokenError{
				Message: "Unable to validate token because project " + project.ID + " is disabled",
			}
		}
		projectDomain, found := s.resources.GetDomain(project.DomainID)
		if !found {
			return session{}, SubjectTokenError{Message: "Could not find domain: " + project.DomainID + "."}
		}
		if !projectDomain.Enabled {
			return session{}, SubjectTokenError{
				Message: "Unable to validate token because domain " + project.DomainID + " is disabled",
			}
		}
		current.project, current.projectDomain = &project, &projectDomain
	}
	user, found := s.resources.GetUser(record.UserID)
	if !found {
		return session{}, NotFoundError{Kind: "user", ID: record.UserID}
	}
	userDomain, found := s.resources.GetDomain(user.DomainID)
	if !found {
		return session{}, SubjectTokenError{Message: "Could not find domain: " + user.DomainID + "."}
	}
	current.user, current.userDomain = user, userDomain
	if record.TrustID != "" {
		if err := s.resolveTrust(&current); err != nil {
			return session{}, err
		}
	}
	if !userDomain.Enabled {
		return session{}, SubjectTokenError{
			Message: "Unable to validate token because domain " + user.DomainID + " is disabled",
		}
	}
	if record.DomainID != "" {
		scoped, found := s.resources.GetDomain(record.DomainID)
		if !found {
			return session{}, SubjectTokenError{Message: "Could not find domain: " + record.DomainID + "."}
		}
		current.domain = &scoped
	}
	if record.CredentialID != "" {
		credential, exists := s.credentials.Get(record.CredentialID)
		if !exists {
			return session{}, SubjectTokenError{Message: "Could not find Application Credential: " + record.CredentialID + "."}
		}
		current.credential = &credential
	}
	if record.AccessTokenID != "" {
		access, found := s.resources.GetOAuth1AccessToken(record.AccessTokenID)
		if !found {
			return session{}, oauth1AccessMissing()
		}
		current.oauth1 = &access
	}
	if record.TrustID == "" {
		roleCredential := current.credential
		// Native roles prefer system/domain scope and OAuth authorization to
		// application-credential role attenuation. Retain the credential on
		// the session for its metadata, access rules and expiry restrictions.
		if current.oauth1 != nil || record.System || record.DomainID != "" {
			roleCredential = nil
		}
		current.roles = s.scopeRoles(record, roleCredential)
		if current.oauth1 != nil {
			authorized := s.impliedRoleIDs(current.oauth1.RoleIDs)
			current.roles = slices.DeleteFunc(current.roles, func(role domain.Role) bool {
				return !slices.Contains(authorized, role.ID)
			})
		}
		if current.federatedRoles() {
			for _, role := range current.roles {
				if full, found := s.resources.GetRole(role.ID); found {
					current.fullRoles = append(current.fullRoles, full)
				}
			}
		}
	}
	if !record.Unscoped() && len(current.roles) == 0 {
		return session{}, tokenMissing(record)
	}
	if record.Revoked {
		return session{}, ErrSubjectTokenNotFound
	}
	return current, nil
}

func (s *Service) scopeRoles(record domain.TokenRecord, credential *domain.ApplicationCredential) []domain.Role {
	var ids []string
	switch {
	case record.Federation != nil && !record.Unscoped() && !record.System:
		return s.rolesByID(s.federatedRoleIDs(record))
	case record.System:
		ids = s.userAssignmentGraph(record.UserID, "").SystemRoleIDs(record.UserID)
	case record.DomainID != "":
		ids = s.userAssignmentGraph(record.UserID, record.DomainID).DomainRoleIDs(record.UserID, record.DomainID)
	case record.ProjectID != "":
		ids = s.userAssignmentGraph(record.UserID, record.ProjectID).ProjectRoleIDs(record.UserID, record.ProjectID)
	}
	if credential != nil {
		// A role can be renamed after the credential recorded it.
		// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L430-L446
		var kept []string
		for _, role := range credential.Roles {
			if slices.Contains(ids, role.ID) {
				kept = append(kept, role.ID)
			}
		}
		return s.rolesByID(kept)
	}
	return s.rolesByID(ids)
}

func (s *Service) rolesByID(ids []string) []domain.Role {
	roles := make([]domain.Role, 0, len(ids))
	for _, id := range ids {
		if role, found := s.resources.GetRole(id); found {
			roles = append(roles, role.Reference())
		}
	}
	return roles
}

type issuance struct {
	userID         string
	methods        []string
	scope          domain.TokenRecord
	credential     *domain.ApplicationCredential
	proof          *session
	trust          *domain.TrustRecord
	federatedProof *session
	// Direct EC2 exchange passes project_id independently from trust_id.
	preserveProjectScope bool
}

func (s *Service) issue(request issuance) (domain.Token, error) {
	if s.sequence == math.MaxUint64 {
		return domain.Token{}, ErrTokenGeneration
	}
	entropy, auditID := s.generate(), s.generate()
	if entropy == "" || auditID == "" {
		return domain.Token{}, ErrTokenGeneration
	}

	s.sequence++
	suffix := "." + strconv.FormatUint(s.sequence, 10)
	record := request.scope
	record.ID = tokenPrefix + entropy + suffix
	record.AuditID = auditID + suffix
	record.UserID = request.userID
	record.Methods = slices.Clone(request.methods)
	record.IssuedAt = s.now()
	record.ExpiresAt = record.IssuedAt.Add(s.ttl)
	if request.proof != nil {
		record.ExpiresAt = request.proof.record.ExpiresAt
		record.AuditChainID = request.proof.record.AuditChainID
		if record.AuditChainID == "" {
			record.AuditChainID = request.proof.record.AuditID
		}
	}
	if request.federatedProof != nil {
		record.ExpiresAt = request.federatedProof.record.ExpiresAt
	}
	if trust := request.trust; trust != nil {
		record.TrustID, record.TrustorID = trust.ID, trust.TrustorUserID
		if !request.preserveProjectScope {
			record.ProjectID = trust.ProjectID
		}
		if trust.ExpiresAt != nil && trust.ExpiresAt.Before(record.ExpiresAt) {
			record.ExpiresAt = *trust.ExpiresAt
		}
	}
	if credential := request.credential; credential != nil {
		record.CredentialID = credential.ID
		if credential.ExpiresAt != nil && credential.ExpiresAt.Before(record.ExpiresAt) {
			record.ExpiresAt = *credential.ExpiresAt
		}
	}
	record.ExpiresAt = record.ExpiresAt.Truncate(time.Second)
	current, err := s.hydrate(record)
	// Only the OAuth1 and mapped plugins leave a disabled user to token validation.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/oauth1.py#L29-L77
	if err == nil && record.AccessTokenID == "" && record.Federation == nil && !s.ownerEnabled(record) {
		err = tokenMissing(record)
	}
	if err != nil {
		var refused RefusedError
		var missing NotFoundError
		if record.TrustID != "" && (errors.As(err, &refused) || errors.As(err, &missing)) {
			return domain.Token{}, err
		}
		var dependency SubjectTokenError
		if (request.credential != nil || record.AccessTokenID != "") && errors.As(err, &dependency) && !dependency.TokenMissing {
			return domain.Token{}, err
		}
		return domain.Token{}, ErrNoProjectAccess
	}
	record.Revoked = s.revokedOnIssue(current)
	s.store.Save(record)
	return current.token(), nil
}

func (c session) token() domain.Token {
	token := domain.Token{
		ID:           c.record.ID,
		AuditID:      c.record.AuditID,
		AuditChainID: c.record.AuditChainID,
		Methods:      slices.Clone(c.record.Methods),
		IssuedAt:     c.record.IssuedAt,
		ExpiresAt:    c.record.ExpiresAt,
		User: domain.User{
			ID: c.user.ID, Name: c.user.Name, Domain: domain.Domain{ID: c.userDomain.ID, Name: c.userDomain.Name},
		},
		PasswordExpiresAt: c.user.PasswordExpiresAt(),
		System:            c.record.System,
		Roles:             slices.Clone(c.roles),
		Federation:        c.record.Federation,
		FederatedRoles:    cloneRoleRecords(c.fullRoles),
	}
	if c.oauth1 != nil {
		token.OAuth1 = &domain.OAuth1Token{AccessTokenID: c.oauth1.ID, ConsumerID: c.oauth1.ConsumerID}
	}
	if c.trust != nil {
		token.Trust = &domain.TokenTrust{
			ID:            c.trust.ID,
			TrustorUserID: c.trust.TrustorUserID,
			TrusteeUserID: c.trust.TrusteeUserID,
			Impersonation: c.trust.Impersonation,
		}
		token.TrustRoles = cloneRoleRecords(c.trustRoles)
		if c.trustProject != nil && c.project != nil && c.trustProject.ID != c.project.ID {
			token.TrustProject = &domain.Project{ID: c.trustProject.ID, Name: c.trustProject.Name}
		}
	}
	if c.project != nil {
		token.Project = &domain.Project{
			ID: c.project.ID, Name: c.project.Name,
			Domain: domain.Domain{ID: c.projectDomain.ID, Name: c.projectDomain.Name},
		}
	}
	if c.domain != nil {
		token.Domain = &domain.Domain{ID: c.domain.ID, Name: c.domain.Name}
	}
	if c.credential != nil {
		credential := c.credential.Clone()
		token.ApplicationCredential = &credential
	}
	return token
}
