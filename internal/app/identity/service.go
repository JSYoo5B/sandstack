package identity

import (
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrInvalidCredentials   = errors.New("invalid identity credentials")
	ErrNoProjectAccess      = errors.New("user has no access to the project")
	ErrInvalidToken         = errors.New("invalid identity token")
	ErrTokenGeneration      = errors.New("identity token generation failed")
	ErrProjectScopeRequired = errors.New("identity token has no project scope")
)

type TokenStore interface {
	Save(record domain.TokenRecord)
	Lookup(id string, now time.Time, expiryWindow time.Duration) (domain.TokenRecord, bool)
	Remove(id string)
	RemoveAudit(auditID string, cascade bool)
	RemoveUser(userID string)
	Clear()
}

type account struct {
	fixture         domain.Fixture
	password        string
	initialPassword string
	configured      bool
}

type Service struct {
	accounts    []account
	ttl         time.Duration
	now         func() time.Time
	generate    func() string
	store       TokenStore
	credentials ApplicationCredentialStore
	entropy     io.Reader
	fixtureIDs  func() string

	ec2Credentials EC2CredentialStore
	ec2Keys        func() string

	mu       sync.Mutex
	sequence uint64
}

// New uses a complete fixture, a nonempty password, a positive TTL, and
// dedicated stores. The clock, generator, and entropy source must be provided.
// The generator returns an unpredictable value or an empty string if entropy is
// unavailable.
func New(
	fixture domain.Fixture,
	password string,
	ttl time.Duration,
	now func() time.Time,
	generate func() string,
	store TokenStore,
	credentials ApplicationCredentialStore,
	entropy io.Reader,
) *Service {
	return &Service{
		accounts: []account{{
			fixture: fixture, password: password, initialPassword: password, configured: true,
		}},
		ttl:         ttl,
		now:         now,
		generate:    generate,
		store:       store,
		credentials: credentials,
		entropy:     entropy,
	}
}

func (s *Service) WithFixture(fixture domain.Fixture, password string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.accounts = append(s.accounts, account{
		fixture: fixture, password: password, initialPassword: password, configured: true,
	})
	return s
}

func (s *Service) Authenticate(credentials domain.Credentials) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, found := s.accountForUser(credentials.User)
	if !found || !passwordMatches(credentials.Password, current.password) {
		return domain.Token{}, ErrInvalidCredentials
	}
	unscoped := credentials.Project == (domain.Selector{})
	if !unscoped {
		project, found := s.project(credentials.Project)
		if !found {
			return domain.Token{}, ErrInvalidCredentials
		}
		if project.ID != current.fixture.Project.ID {
			return domain.Token{}, ErrNoProjectAccess
		}
	}

	return s.issue(current.fixture, nil, nil, unscoped)
}

func (s *Service) AuthenticateApplicationCredential(auth domain.ApplicationCredentialAuth) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var credential domain.ApplicationCredential
	var owner account
	if auth.ID != "" {
		var exists bool
		credential, exists = s.credentials.Get(auth.ID)
		if !exists {
			return domain.Token{}, ErrApplicationCredentialNotFound
		}
		if owner, exists = s.accountForUserID(credential.UserID); !exists {
			return domain.Token{}, ErrInvalidCredentials
		}
	} else {
		var found bool
		if owner, found = s.accountForUser(auth.User); !found {
			return domain.Token{}, ErrInvalidCredentials
		}
		named := s.credentials.List(owner.fixture.User.ID, auth.Name)
		if len(named) != 1 {
			return domain.Token{}, ErrInvalidCredentials
		}
		credential = named[0]
	}
	if auth.Secret == "" || !verifySecret(credential, auth.Secret) ||
		(credential.ExpiresAt != nil && !s.now().Before(*credential.ExpiresAt)) {
		return domain.Token{}, ErrInvalidCredentials
	}
	return s.issue(owner.fixture, &credential, nil, credential.ProjectID == "")
}

func (s *Service) issue(
	fixture domain.Fixture,
	credential *domain.ApplicationCredential,
	proof *domain.Token,
	unscoped bool,
) (domain.Token, error) {
	if s.sequence == math.MaxUint64 {
		return domain.Token{}, ErrTokenGeneration
	}
	entropy, auditID := s.generate(), s.generate()
	if entropy == "" || auditID == "" {
		return domain.Token{}, ErrTokenGeneration
	}

	// Keep token and audit IDs distinct across issuances, including after reset.
	s.sequence++
	suffix := "." + strconv.FormatUint(s.sequence, 10)
	id := entropy + suffix
	auditID += suffix
	issuedAt := s.now()
	expiresAt := issuedAt.Add(s.ttl)
	auditChainID := ""
	if proof != nil {
		expiresAt = proof.ExpiresAt
		auditChainID = proof.AuditChainID
		if auditChainID == "" {
			auditChainID = proof.AuditID
		}
	}
	credentialID := ""
	if credential != nil {
		credentialID = credential.ID
		if credential.ExpiresAt != nil && credential.ExpiresAt.Before(expiresAt) {
			expiresAt = *credential.ExpiresAt
		}
		credential = cloneTokenCredential(*credential)
	}
	if unscoped {
		fixture.Project = domain.Project{}
		fixture.Role = domain.Role{}
	}
	s.store.Save(domain.TokenRecord{
		ID: id, AuditID: auditID, AuditChainID: auditChainID, IssuedAt: issuedAt, ExpiresAt: expiresAt,
		UserID: fixture.User.ID, CredentialID: credentialID, Unscoped: unscoped,
	})
	return domain.Token{
		ID:                    id,
		AuditID:               auditID,
		AuditChainID:          auditChainID,
		Unscoped:              unscoped,
		IssuedAt:              issuedAt,
		ExpiresAt:             expiresAt,
		Fixture:               fixture,
		ApplicationCredential: credential,
	}, nil
}

func (s *Service) Validate(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.session(token)
	return err
}

// ProjectForToken returns the project bound to a live token.
func (s *Service) ProjectForToken(token string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err == nil && current.projectID == "" {
		return "", ErrProjectScopeRequired
	}
	return current.projectID, err
}

func (s *Service) UserForToken(token string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	return current.userID, err
}

func (s *Service) InvalidateTokens() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Clear()
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Clear()
	s.credentials.Clear()
	if s.ec2Credentials != nil {
		s.ec2Credentials.Clear()
	}
	s.accounts = slices.DeleteFunc(s.accounts, func(existing account) bool { return !existing.configured })
	for i := range s.accounts {
		s.accounts[i].password = s.accounts[i].initialPassword
	}
}

type session struct {
	userID     string
	projectID  string
	role       domain.Role
	credential *domain.ApplicationCredential
}

func (s session) restricted() bool {
	return s.credential != nil && s.credential.Restricted()
}

func (s *Service) session(token string) (session, error) {
	record, valid := s.store.Lookup(token, s.now(), 0)
	if !valid {
		return session{}, ErrInvalidToken
	}
	owner, found := s.accountForUserID(record.UserID)
	if !found {
		s.store.Remove(token)
		return session{}, ErrInvalidToken
	}
	fixture := owner.fixture
	current := session{userID: fixture.User.ID, projectID: fixture.Project.ID, role: fixture.Role}
	if record.Unscoped {
		current.projectID = ""
		current.role = domain.Role{}
	}
	if record.CredentialID != "" {
		credential, exists := s.credentials.Get(record.CredentialID)
		if !exists {
			s.store.Remove(token)
			return session{}, ErrInvalidToken
		}
		current.credential = &credential
	}
	return current, nil
}

// InvalidateToken removes one issued token and leaves other sessions usable.
func (s *Service) InvalidateToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Remove(token)
}

func (s *Service) accountForUser(selector domain.Selector) (account, bool) {
	for _, candidate := range s.accounts {
		user := candidate.fixture.User
		if matches(selector, user.ID, user.Name, user.Domain) {
			return candidate, true
		}
	}
	return account{}, false
}

func (s *Service) accountForUserID(userID string) (account, bool) {
	for _, candidate := range s.accounts {
		if candidate.fixture.User.ID == userID {
			return candidate, true
		}
	}
	return account{}, false
}

func (s *Service) project(selector domain.Selector) (domain.Project, bool) {
	for _, candidate := range s.accounts {
		project := candidate.fixture.Project
		if matches(selector, project.ID, project.Name, project.Domain) {
			return project, true
		}
	}
	return domain.Project{}, false
}

func matches(selector domain.Selector, id, name string, namespace domain.Domain) bool {
	if selector.ID != "" {
		return selector.ID == id && selector.Name == "" &&
			selector.DomainID == "" && selector.DomainName == ""
	}
	if selector.Name == "" || selector.Name != name {
		return false
	}
	if selector.DomainID != "" {
		return selector.DomainID == namespace.ID && selector.DomainName == ""
	}
	return selector.DomainName != "" && selector.DomainName == namespace.Name
}
