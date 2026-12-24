package identity

import (
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrInvalidCredentials   = errors.New("invalid identity credentials")
	ErrNoProjectAccess      = errors.New("user has no access to the requested scope")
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
	RemoveUserIssuedBefore(userID string, limit time.Time)
	Clear()
}

type Service struct {
	resources   ResourceRepository
	store       TokenStore
	credentials ApplicationCredentialStore
	enforcer    *policy.Enforcer
	bootstrap   Bootstrap
	ttl         time.Duration
	now         func() time.Time
	generate    func() string
	entropy     io.Reader
	resourceIDs func() string

	// A nil baseline is uninitialized; the zero clock value is a valid timestamp.
	bootstrapAdminCreatedAt   *time.Time
	bootstrapFixtureCreatedAt *time.Time

	credentialRecords CredentialStore
	ec2Keys           func() string

	mu       sync.Mutex
	sequence uint64
}

func New(
	bootstrap Bootstrap,
	ttl time.Duration,
	now func() time.Time,
	generate func() string,
	resources ResourceRepository,
	store TokenStore,
	credentials ApplicationCredentialStore,
	entropy io.Reader,
) (*Service, error) {
	enforcer, err := policy.NewEnforcer(policyRules)
	if err != nil {
		return nil, err
	}
	s := &Service{
		resources:   resources,
		store:       store,
		credentials: credentials,
		enforcer:    enforcer,
		bootstrap:   bootstrap,
		ttl:         ttl,
		now:         now,
		generate:    generate,
		entropy:     entropy,
	}
	if err := s.runBootstrap(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) WithResourceIDs(generate func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.resourceIDs = generate
	return s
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
	if err != nil {
		return "", err
	}
	if current.project == nil {
		return "", ErrProjectScopeRequired
	}
	return current.project.ID, nil
}

func (s *Service) UserForToken(token string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	return current.userID(), err
}

func (s *Service) HasProject(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	project, found := s.resources.GetProject(projectID)
	return found && !project.IsDomain
}

type TokenContext struct {
	UserID          string
	UserName        string
	UserDomainID    string
	ProjectID       string
	ProjectName     string
	ProjectDomainID string
	DomainID        string
	System          bool
	Roles           []domain.Role
}

func (s *Service) TokenContext(token string) (TokenContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return TokenContext{}, err
	}
	context := TokenContext{
		UserID:       current.user.ID,
		UserName:     current.user.Name,
		UserDomainID: current.user.DomainID,
		System:       current.record.System,
		Roles:        slices.Clone(current.roles),
	}
	if current.project != nil {
		context.ProjectID = current.project.ID
		context.ProjectName = current.project.Name
		context.ProjectDomainID = current.project.DomainID
	}
	if current.domain != nil {
		context.DomainID = current.domain.ID
	}
	return context, nil
}

func (s *Service) InvalidateTokens() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Clear()
}

// InvalidateToken removes one issued token and leaves other sessions usable.
func (s *Service) InvalidateToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Remove(token)
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.store.Clear()
	s.credentials.Clear()
	if s.credentialRecords != nil {
		s.credentialRecords.Clear()
	}
	s.resources.Clear()
	_ = s.runBootstrap()
}
