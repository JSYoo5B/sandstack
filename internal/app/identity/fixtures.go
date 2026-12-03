package identity

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrInvalidFixture       = errors.New("fixture username, password, and project name are required")
	ErrFixtureUserExists    = errors.New("fixture username already exists")
	ErrFixtureProjectExists = errors.New("fixture project name already exists")
	ErrFixtureNotFound      = errors.New("fixture not found")
	ErrPrimaryFixture       = errors.New("primary fixture cannot be removed")
	ErrFixtureGeneration    = errors.New("fixture ID generation failed")
)

type FixtureRequest struct {
	Username    string
	Password    string
	ProjectName string
}

func (s *Service) WithFixtureIDs(generate func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.fixtureIDs = generate
	return s
}

func (s *Service) CreateFixture(request FixtureRequest) (domain.Fixture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(request.Username) == "" || strings.TrimSpace(request.ProjectName) == "" ||
		request.Password == "" {
		return domain.Fixture{}, ErrInvalidFixture
	}
	for _, existing := range s.accounts {
		if existing.fixture.User.Name == request.Username {
			return domain.Fixture{}, ErrFixtureUserExists
		}
		if existing.fixture.Project.Name == request.ProjectName {
			return domain.Fixture{}, ErrFixtureProjectExists
		}
	}
	userID, projectID, err := s.newFixtureIDs()
	if err != nil {
		return domain.Fixture{}, err
	}

	primary := s.accounts[0].fixture
	fixture := domain.Fixture{
		User:    domain.User{ID: userID, Name: request.Username, Domain: primary.User.Domain},
		Project: domain.Project{ID: projectID, Name: request.ProjectName, Domain: primary.Project.Domain},
		Role:    primary.Role,
	}
	s.accounts = append(s.accounts, account{
		fixture: fixture, password: request.Password, initialPassword: request.Password,
	})
	return fixture, nil
}

func (s *Service) newFixtureIDs() (string, string, error) {
	if s.fixtureIDs == nil {
		return "", "", ErrFixtureGeneration
	}
	userID, projectID := s.fixtureIDs(), s.fixtureIDs()
	if userID == "" || projectID == "" || userID == projectID {
		return "", "", ErrFixtureGeneration
	}
	for _, existing := range s.accounts {
		ids := []string{existing.fixture.User.ID, existing.fixture.Project.ID}
		if slices.Contains(ids, userID) || slices.Contains(ids, projectID) {
			return "", "", ErrFixtureGeneration
		}
	}
	return userID, projectID, nil
}

func (s *Service) ListFixtures() []domain.Fixture {
	s.mu.Lock()
	defer s.mu.Unlock()

	fixtures := make([]domain.Fixture, len(s.accounts))
	for i, existing := range s.accounts {
		fixtures[i] = existing.fixture
	}
	return fixtures
}

func (s *Service) RemoveFixture(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := slices.IndexFunc(s.accounts, func(existing account) bool {
		return existing.fixture.User.ID == userID
	})
	if i < 0 {
		return ErrFixtureNotFound
	}
	if i == 0 {
		return ErrPrimaryFixture
	}
	projectID := s.accounts[i].fixture.Project.ID
	s.accounts = slices.Delete(s.accounts, i, i+1)
	s.store.RemoveUser(userID)
	for _, credential := range s.credentials.List(userID, "") {
		s.credentials.Remove(credential.ID)
	}
	if s.ec2Credentials != nil {
		s.ec2Credentials.RemoveUser(userID)
		s.ec2Credentials.RemoveProject(projectID)
	}
	return nil
}
